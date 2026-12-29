package app

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// armed 等待调度器挂起新计时器（数量超过 prev），返回当前计时器数量。
func armed(t *testing.T, env *testEnv, prev int) int {
	t.Helper()
	waitCond(t, 2*time.Second, "scheduler arms next timer", func() bool { return env.after.count() > prev })
	return env.after.count()
}

// fireTimer 触发第 n 个计时器（1 起，即 after.at(n-1)）。
func fireTimer(t *testing.T, env *testEnv, n int) {
	t.Helper()
	ch := env.after.at(n - 1).ch
	select {
	case ch <- time.Now():
	default:
		t.Fatalf("timer %d was already fired", n-1)
	}
}

func TestSchedulerFiresSkipsWhileRunningAndNotifies(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	img := pngData(t, 640, 360)

	var mu sync.Mutex
	starts := 0
	release := make(chan struct{})
	blocked := make(chan struct{}, 8)
	mux := http.NewServeMux()
	mux.HandleFunc("/gated", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		starts++
		mu.Unlock()
		select {
		case blocked <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(img)
	})
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	startCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return starts
	}

	src := env.addLocal("定时源", srv.URL+"/gated", model.MethodDirect, "", "组")
	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeSelected
		s.SelectedSourceID = src.ID
		s.AutoEnable = true
		s.Interval = "1h"
	})
	c := armed(t, env, 0)
	if d := env.after.at(c - 1).d; d != time.Hour {
		t.Fatalf("scheduler interval = %v, want 1h", d)
	}

	// 第一次到点 → 发起定时任务，服务器收到请求后阻塞。
	fireTimer(t, env, c)
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatalf("scheduled job never reached the server; events=%s", describeEvents(env.snapshot()))
	}
	env.waitFor(3*time.Second, "scheduled FetchStarted", func(evs []Event) bool {
		s := eventsOf[FetchStarted](evs)
		return len(s) == 1 && s[0].Job == 1 && s[0].Reason == ReasonScheduled
	})
	if !ctrl.JobRunning() {
		t.Fatalf("job should be running")
	}
	// 调度器触发后立即挂起下一个计时器。
	c = armed(t, env, c)

	// 任务仍在进行时再次到点 → 跳过，不打断当前任务也不开始新任务。
	fireTimer(t, env, c)
	c = armed(t, env, c)
	time.Sleep(80 * time.Millisecond)
	if got := startCount(); got != 1 {
		t.Errorf("scheduler started %d requests while job was running, want 1", got)
	}
	if n := len(eventsOf[FetchStarted](env.snapshot())); n != 1 {
		t.Errorf("FetchStarted count = %d, want 1: %s", n, describeEvents(env.snapshot()))
	}

	// 放行下载 → 定时任务成功。
	close(release)
	done := env.waitDone(t, 1)
	if done.Job != 1 || done.Reason != ReasonScheduled || done.Wallpaper.Name != "定时源" {
		t.Fatalf("scheduled done = %+v", done)
	}
	waitCond(t, 2*time.Second, "job idle", func() bool { return !ctrl.JobRunning() })
	// 默认通知级别为"仅失败"：定时任务成功不通知。
	time.Sleep(40 * time.Millisecond)
	if ns := env.noticeSnapshot(); len(ns) != 0 {
		t.Errorf("scheduled success with notify=errors must not notify: %+v", ns)
	}

	// 通知级别改为"全部" → 定时成功也通知。
	env.updateSettings(t, func(s *model.Settings) { s.AutoChangeNotify = model.NotifyAll })
	c = armed(t, env, c)
	fireTimer(t, env, c)
	done = env.waitDone(t, 2)
	if done.Job != 2 || done.Reason != ReasonScheduled || done.Wallpaper.Name != "定时源" {
		t.Errorf("second scheduled done = %+v", done)
	}
	c = armed(t, env, c)
	waitCond(t, 2*time.Second, "scheduled success notice", func() bool { return len(env.noticeSnapshot()) >= 1 })
	ns := env.noticeSnapshot()
	if !ns[0].Success || ns[0].Reason != ReasonScheduled || ns[0].Wallpaper.Name != "定时源" || ns[0].Err != nil {
		t.Errorf("success notice = %+v", ns[0])
	}
	waitCond(t, 2*time.Second, "job idle", func() bool { return !ctrl.JobRunning() })

	// 源改为失败地址 → 定时任务失败，按"全部"级别同样通知。
	if err := ctrl.UpdateLocalSource(model.Source{
		ID: src.ID, Name: "定时源", URL: srv.URL + "/fail", Method: model.MethodDirect, Group: "组", Enabled: true,
	}); err != nil {
		t.Fatalf("UpdateLocalSource: %v", err)
	}
	fireTimer(t, env, c)
	c = armed(t, env, c)
	f := env.waitFailure(t, 1)
	if f.Job != 3 || f.Reason != ReasonScheduled || codedCode(f.Err) != "http_status" {
		t.Fatalf("scheduled failure = %+v", f)
	}
	waitCond(t, 2*time.Second, "scheduled failure notice", func() bool { return len(env.noticeSnapshot()) >= 2 })
	ns = env.noticeSnapshot()
	if ns[1].Success || ns[1].Err == nil || ns[1].Reason != ReasonScheduled || codedCode(ns[1].Err) != "http_status" {
		t.Errorf("failure notice = %+v", ns[1])
	}
	waitCond(t, 2*time.Second, "job idle", func() bool { return !ctrl.JobRunning() })

	// 关闭自动更换 → 调度器停止，不再挂起新计时器。
	env.updateSettings(t, func(s *model.Settings) { s.AutoEnable = false })
	time.Sleep(40 * time.Millisecond)
	cnt := env.after.count()
	time.Sleep(60 * time.Millisecond)
	if env.after.count() != cnt {
		t.Errorf("scheduler kept arming timers after disable: %d -> %d", cnt, env.after.count())
	}
	if ctrl.JobRunning() {
		t.Errorf("no job should be running at the end")
	}
}

func TestAfterFetchNotifyRules(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	wp := Wallpaper{Name: "图"}
	cerr := model.Err("http_status", 500)
	setMode := func(mode string) {
		env.updateSettings(t, func(s *model.Settings) { s.AutoChangeNotify = mode })
	}

	// 手动：任何情况都不通知。
	setMode(model.NotifyAll)
	ctrl.afterFetch(ReasonManual, wp, nil)
	ctrl.afterFetch(ReasonManual, Wallpaper{}, cerr)
	if len(env.noticeSnapshot()) != 0 {
		t.Fatalf("manual must never notify: %+v", env.noticeSnapshot())
	}

	// 托盘：总是通知（不受通知级别影响）。
	setMode(model.NotifyOff)
	ctrl.afterFetch(ReasonTray, wp, nil)
	ctrl.afterFetch(ReasonTray, Wallpaper{}, cerr)
	ns := env.noticeSnapshot()
	if len(ns) != 2 || !ns[0].Success || ns[0].Reason != ReasonTray || ns[0].Wallpaper.Name != "图" || ns[1].Success || ns[1].Err == nil {
		t.Fatalf("tray notices wrong: %+v", ns)
	}

	// 定时 + off：成功与失败都不通知。
	ctrl.afterFetch(ReasonScheduled, wp, nil)
	ctrl.afterFetch(ReasonScheduled, Wallpaper{}, cerr)
	if len(env.noticeSnapshot()) != 2 {
		t.Errorf("scheduled with notify=off must not notify: %+v", env.noticeSnapshot())
	}

	// 定时 + errors：仅失败通知。
	setMode(model.NotifyErrors)
	ctrl.afterFetch(ReasonScheduled, wp, nil)
	if len(env.noticeSnapshot()) != 2 {
		t.Errorf("scheduled success with notify=errors must not notify")
	}
	ctrl.afterFetch(ReasonScheduled, Wallpaper{}, cerr)
	ns = env.noticeSnapshot()
	if len(ns) != 3 || ns[2].Success || ns[2].Reason != ReasonScheduled || ns[2].Err == nil {
		t.Errorf("scheduled failure notice wrong: %+v", ns)
	}

	// 定时 + all：成功与失败都通知。
	setMode(model.NotifyAll)
	ctrl.afterFetch(ReasonScheduled, wp, nil)
	ctrl.afterFetch(ReasonScheduled, Wallpaper{}, cerr)
	ns = env.noticeSnapshot()
	if len(ns) != 5 || !ns[3].Success || ns[3].Wallpaper.Name != "图" || ns[4].Success {
		t.Errorf("scheduled notices with notify=all wrong: %+v", ns)
	}

	// 没有 Notifier 时不 panic、不记录。
	ctrl.SetNotifier(nil)
	ctrl.afterFetch(ReasonTray, wp, nil)
	if len(env.noticeSnapshot()) != 5 {
		t.Errorf("nil notifier must be a no-op")
	}

	// Shutdown 之后不再通知。
	ctrl.SetNotifier(env.onNotice)
	ctrl.Shutdown()
	ctrl.afterFetch(ReasonTray, wp, nil)
	if len(env.noticeSnapshot()) != 5 {
		t.Errorf("notifier called after shutdown")
	}
}

func TestTrayFetchRandomAlwaysNotifies(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("托盘源", base+"/img.png", model.MethodDirect, "", "组")

	// 通知级别为 off 时，托盘"立即换一张"仍通知。
	env.updateSettings(t, func(s *model.Settings) { s.AutoChangeNotify = model.NotifyOff })

	ctrl.FetchRandom(ReasonTray)
	done := env.waitDone(t, 1)
	if done.Job != 1 || done.Reason != ReasonTray || done.Wallpaper.Name != "托盘源" {
		t.Fatalf("tray done = %+v", done)
	}
	waitCond(t, 2*time.Second, "tray success notice", func() bool { return len(env.noticeSnapshot()) >= 1 })
	ns := env.noticeSnapshot()
	if !ns[0].Success || ns[0].Reason != ReasonTray || ns[0].Wallpaper.Name != "托盘源" {
		t.Errorf("tray success notice = %+v", ns[0])
	}
	waitCond(t, 2*time.Second, "job idle", func() bool { return !ctrl.JobRunning() })

	// 托盘取图失败也通知。
	if err := ctrl.UpdateLocalSource(model.Source{
		ID: src.ID, Name: "托盘源", URL: base + "/fail", Method: model.MethodDirect, Group: "组", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	ctrl.FetchRandom(ReasonTray)
	f := env.waitFailure(t, 1)
	if f.Job != 2 || f.Reason != ReasonTray || codedCode(f.Err) != "http_status" {
		t.Fatalf("tray failure = %+v", f)
	}
	waitCond(t, 2*time.Second, "tray failure notice", func() bool { return len(env.noticeSnapshot()) >= 2 })
	ns = env.noticeSnapshot()
	if ns[1].Success || ns[1].Reason != ReasonTray || codedCode(ns[1].Err) != "http_status" {
		t.Errorf("tray failure notice = %+v", ns[1])
	}
}
