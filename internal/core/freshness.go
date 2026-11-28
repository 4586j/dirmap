package core

import (
	"context"
	"database/sql"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// WatchMaps 监听 map 目录，文件变更后去抖 ~1s 再整体重载索引，保持新鲜度。
// 只读真实文件、只写索引库；日志走标准 logger（stderr），stdio 传输下不污染 stdout。
// 阻塞运行，应在 goroutine 中调用；ctx 取消即退出。
func WatchMaps(ctx context.Context, db *sql.DB, dirs []string) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	for _, dir := range dirs {
		if err := w.Add(dir); err != nil {
			log.Printf("dirmap: 监听 %s 失败: %v", dir, err)
		}
	}

	const debounce = time.Second
	var timer *time.Timer
	var fire <-chan time.Time
	schedule := func() {
		if timer != nil {
			timer.Stop()
		}
		timer = time.NewTimer(debounce)
		fire = timer.C
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(ev.Name), ".md") {
				continue
			}
			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) != 0 {
				schedule()
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			log.Printf("dirmap: 监听错误: %v", err)
		case <-fire:
			fire = nil
			n, err := LoadMaps(db, dirs)
			if err != nil {
				log.Printf("dirmap: 重载地图失败: %v", err)
			} else {
				log.Printf("dirmap: 地图变更，已重载 %d 条", n)
			}
		}
	}
}