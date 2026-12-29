// Package logx 提供按大小轮转的日志文件（logs/app.log → app.log.1 …）。
package logx

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// 默认轮转参数。
const (
	DefaultMaxBytes = 5 << 20 // 单个日志文件 5 MiB
	DefaultMaxFiles = 3       // 保留 3 个历史文件
	FileName        = "app.log"
)

// Rotator 是带大小轮转的文件写入器，可安全并发写入。
type Rotator struct {
	mu       sync.Mutex
	dir      string
	maxBytes int64
	maxFiles int
	file     *os.File
	size     int64
}

// Open 打开（或创建）dir/app.log 追加写入并按大小轮转。
func Open(dir string) (*Rotator, error) {
	return OpenWith(dir, DefaultMaxBytes, DefaultMaxFiles)
}

// OpenWith 以自定义上限打开轮转日志。
func OpenWith(dir string, maxBytes int64, maxFiles int) (*Rotator, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("logx: create %s: %w", dir, err)
	}
	r := &Rotator{dir: dir, maxBytes: maxBytes, maxFiles: maxFiles}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Rotator) path() string { return filepath.Join(r.dir, FileName) }

func (r *Rotator) open() error {
	f, err := os.OpenFile(r.path(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("logx: open log: %w", err)
	}
	if info, err := f.Stat(); err == nil {
		r.size = info.Size()
	}
	r.file = f
	return nil
}

// Write 实现 io.Writer；写入前若将超过上限则先轮转。
func (r *Rotator) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return 0, os.ErrClosed
	}
	if r.size > 0 && r.size+int64(len(p)) > r.maxBytes {
		if err := r.rotate(); err != nil {
			// 轮转失败时继续写入当前文件，不丢日志。
			_ = err
		}
	}
	n, err := r.file.Write(p)
	r.size += int64(n)
	return n, err
}

// rotate 关闭当前文件并依次重命名 app.log.(i) → app.log.(i+1)，再新建 app.log。
func (r *Rotator) rotate() error {
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
	for i := r.maxFiles - 1; i >= 1; i-- {
		old := fmt.Sprintf("%s.%d", r.path(), i)
		next := fmt.Sprintf("%s.%d", r.path(), i+1)
		if _, err := os.Stat(old); err == nil {
			_ = os.Remove(next)
			_ = os.Rename(old, next)
		}
	}
	if _, err := os.Stat(r.path()); err == nil {
		_ = os.Remove(fmt.Sprintf("%s.1", r.path()))
		_ = os.Rename(r.path(), fmt.Sprintf("%s.1", r.path()))
	}
	r.size = 0
	return r.open()
}

// Close 关闭日志文件。
func (r *Rotator) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

// Logger 打开 dir/app.log 并返回标准库 Logger 与底层 Rotator（用于关闭）。
func Logger(dir string) (*log.Logger, *Rotator, error) {
	r, err := Open(dir)
	if err != nil {
		return nil, nil, err
	}
	return log.New(io.Writer(r), "", log.LstdFlags|log.Lmsgprefix), r, nil
}

// NewLogger 返回写入 rotator 的 Logger（prefix 可为空）。
func NewLogger(w io.Writer, prefix string) *log.Logger {
	return log.New(w, prefix, log.LstdFlags)
}

var _ = time.Now
