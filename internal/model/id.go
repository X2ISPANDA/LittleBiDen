package model

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// NewLocalID 生成一个新的本地自定义源 id："local-" + 6 位十六进制随机数。
// existing 非空时保证不与其中已有的 id 冲突（大小写不敏感比较）。
func NewLocalID(existing map[string]bool) string {
	for {
		var b [3]byte
		if _, err := rand.Read(b[:]); err != nil {
			// 极端情况下随机源不可用：退化为固定前缀 + 计数式伪随机。
			panic("crypto/rand unavailable: " + err.Error())
		}
		id := LocalIDPrefix + hex.EncodeToString(b[:])
		if existing == nil || !hasID(existing, id) {
			return id
		}
	}
}

func hasID(existing map[string]bool, id string) bool {
	if existing[id] {
		return true
	}
	for k := range existing {
		if strings.EqualFold(k, id) {
			return true
		}
	}
	return false
}
