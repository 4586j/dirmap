package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	DiskwatchExe = `D:\al\tools\diskwatch\bin\diskwatch.exe`
	DiskwatchDB  = `D:\al\tools\diskwatch\bin\data\diskwatch.db`
)

var (
	dwMu        sync.Mutex
	dwConfigExe string
	dwConfigDB  string
	dwPool      *sql.DB
	dwPoolPath  string
)

// SetDiskwatchPaths 由外部配置设置 diskwatch 路径（环境变量优先级更高）。
func SetDiskwatchPaths(exe, dbPath string) {
	dwMu.Lock()
	if s := strings.TrimSpace(exe); s != "" {
		dwConfigExe = s
	}
	if s := strings.TrimSpace(dbPath); s != "" {
		if dwPool != nil && dwConfigDB != s {
			_ = dwPool.Close()
			dwPool = nil
			dwPoolPath = ""
		}
		dwConfigDB = s
	}
	dwMu.Unlock()
}

func diskwatchExePath() string {
	if p := strings.TrimSpace(os.Getenv("DIRMAP_DISKWATCH_EXE")); p != "" {
		return p
	}
	dwMu.Lock()
	cfg := dwConfigExe
	dwMu.Unlock()
	if cfg != "" {
		return cfg
	}
	return DiskwatchExe
}

func diskwatchDBPath() string {
	if p := strings.TrimSpace(os.Getenv("DIRMAP_DISKWATCH_DB")); p != "" {
		return p
	}
	dwMu.Lock()
	cfg := dwConfigDB
	dwMu.Unlock()
	if cfg != "" {
		return cfg
	}
	return DiskwatchDB
}

// DiskwatchStatus 描述 diskwatch 活动后端的健康状态。
type DiskwatchStatus struct {
	OK            bool   `json:"ok"`
	DBReadable    bool   `json:"db_readable"`
	ExeExists     bool   `json:"exe_exists"`
	DBPath        string `json:"db_path"`
	LatestWriteTs int64  `json:"latest_write_ts,omitempty"`
	Error         string `json:"error,omitempty"`
}

type DiskRow struct {
	Path       string  `json:"path"`
	Bytes      int64   `json:"bytes"`
	Ops        int64   `json:"ops"`
	First      int64   `json:"first"`
	Last       int64   `json:"last"`
	Process    *string `json:"process"`
	UsageBytes *int64  `json:"usage_bytes"`
	UsageFiles *int64  `json:"usage_files"`
	UsageState *string `json:"usage_state"`
}

type DiskTopResult struct {
	OK        bool      `json:"ok"`
	Group     string    `json:"group"`
	From      int64     `json:"from"`
	To        int64     `json:"to"`
	FromHuman string    `json:"from_human"`
	ToHuman   string    `json:"to_human"`
	Rows      []DiskRow `json:"rows"`
}

type AlertRow struct {
	Ts      int64  `json:"ts"`
	Path    string `json:"path"`
	Process string `json:"process"`
	Bytes   int64  `json:"bytes"`
}

type ActivityStats struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Ops   int64  `json:"ops"`
	Files int64  `json:"files"`
	First int64  `json:"first"`
	Last  int64  `json:"last"`
	From  int64  `json:"from"`
	To    int64  `json:"to"`
}

// parseLast 支持 30m / 1h / 2d / 45s，返回秒数。
func parseLast(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 86400, nil
	}
	unit := s[len(s)-1]
	numPart := s[:len(s)-1]
	n, err := strconv.ParseInt(numPart, 10, 64)
	if err != nil {
		// 尝试标准 duration（如 "1h30m"）
		if d, e := time.ParseDuration(s); e == nil {
			return int64(d.Seconds()), nil
		}
		return 0, fmt.Errorf("无法解析时间段 %q（示例 30m/1h/2d）", s)
	}
	switch unit {
	case 's':
		return n, nil
	case 'm':
		return n * 60, nil
	case 'h':
		return n * 3600, nil
	case 'd':
		return n * 86400, nil
	default:
		return 0, fmt.Errorf("未知时间单位 %q", string(unit))
	}
}

// DiskTop 子进程调 diskwatch top --json（列表参数，无 shell）。
func DiskTop(by, last, contains string, limit int, usage bool) (*DiskTopResult, error) {
	switch by {
	case "file", "dir", "process":
	default:
		return nil, fmt.Errorf("by 只支持 file/dir/process，收到 %q", by)
	}
	if limit <= 0 {
		limit = 20
	}
	args := []string{"top", "--by", by, "--last", last, "--json", "--limit", strconv.Itoa(limit)}
	if contains != "" {
		args = append(args, "--contains", contains)
	}
	if !usage {
		args = append(args, "--no-usage")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, diskwatchExePath(), args...).Output()
	if err != nil {
		return nil, fmt.Errorf("调用 diskwatch 失败: %w", err)
	}
	var res DiskTopResult
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("解析 diskwatch JSON 失败: %w", err)
	}
	if !res.OK {
		return nil, fmt.Errorf("diskwatch 返回 ok=false")
	}
	if res.Rows == nil {
		res.Rows = []DiskRow{}
	}
	return &res, nil
}

// getDiskwatchRO 懒初始化并复用只读连接池，按当前路径缓存；先检查文件存在性以便优雅降级。
func getDiskwatchRO() (*sql.DB, error) {
	path := diskwatchDBPath()
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("diskwatch 数据库不可访问 %s: %w", path, err)
	}
	dwMu.Lock()
	defer dwMu.Unlock()
	if dwPool != nil && dwPoolPath == path {
		return dwPool, nil
	}
	if dwPool != nil {
		_ = dwPool.Close()
		dwPool = nil
		dwPoolPath = ""
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	dwPool = db
	dwPoolPath = path
	return dwPool, nil
}

// DiskwatchHealth 检测 diskwatch 可执行文件、只读数据库及最新写入时间。
func DiskwatchHealth() DiskwatchStatus {
	exePath := diskwatchExePath()
	dbPath := diskwatchDBPath()
	st := DiskwatchStatus{DBPath: dbPath}
	if _, err := os.Stat(exePath); err == nil {
		st.ExeExists = true
	}
	db, err := getDiskwatchRO()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	var latest int64
	if err := db.QueryRow(`SELECT COALESCE(max(ts), 0) FROM writes`).Scan(&latest); err != nil {
		st.Error = fmt.Sprintf("查询 diskwatch writes 表失败: %v", err)
		return st
	}
	st.DBReadable = true
	st.LatestWriteTs = latest
	st.OK = st.DBReadable && st.ExeExists
	if !st.ExeExists {
		st.Error = fmt.Sprintf("diskwatch 可执行文件不存在: %s", exePath)
	}
	return st
}

// DiskAlerts 只读查询大写入告警。
func DiskAlerts(last string, limit int) ([]AlertRow, error) {
	secs, err := parseLast(last)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	from := time.Now().Unix() - secs
	db, err := getDiskwatchRO()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(
		"SELECT ts,path,process,bytes FROM alerts WHERE ts>=? ORDER BY bytes DESC LIMIT ?", from, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertRow, 0)
	for rows.Next() {
		var a AlertRow
		if err := rows.Scan(&a.Ts, &a.Path, &a.Process, &a.Bytes); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ProjectWrites 只读统计某路径前缀在时间段内的写入（LIKE ESCAPE 精确前缀）。
func ProjectWrites(path, last string) (*ActivityStats, error) {
	secs, err := parseLast(last)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	from := now - secs
	db, err := getDiskwatchRO()
	if err != nil {
		return nil, err
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(path)
	var st ActivityStats
	st.Path = path
	st.From = from
	st.To = now
	err = db.QueryRow(`
		SELECT COALESCE(sum(bytes),0), COALESCE(sum(ops),0), count(DISTINCT path),
		       COALESCE(min(ts),0), COALESCE(max(ts),0)
		FROM writes WHERE path LIKE ? ESCAPE '\' AND ts>=?`, esc+"%", from).
		Scan(&st.Bytes, &st.Ops, &st.Files, &st.First, &st.Last)
	if err != nil {
		return nil, err
	}
	return &st, nil
}