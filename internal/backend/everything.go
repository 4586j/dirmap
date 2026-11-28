package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const defaultEverythingDLLPath = `E:\tools\dirmap\lib\Everything64.dll`

// FileHit 是 Everything 的一条文件名命中。
type FileHit struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

var (
	evMu               sync.Mutex
	evConfigDLLPath    string
	evLoadedPath       string
	evDLL              *windows.LazyDLL
	pSetSearch         *windows.LazyProc
	pSetRequestFlags   *windows.LazyProc
	pSetMax            *windows.LazyProc
	pQuery             *windows.LazyProc
	pGetNumResults     *windows.LazyProc
	pGetResultFileName *windows.LazyProc
	pGetResultPath     *windows.LazyProc
	pGetResultSize     *windows.LazyProc
	pGetLastError      *windows.LazyProc
)

// SetEverythingDLLPath 由外部配置设置 Everything64.dll 路径（环境变量 DIRMAP_EVERYTHING_DLL 优先级更高）。
func SetEverythingDLLPath(path string) {
	evMu.Lock()
	evConfigDLLPath = strings.TrimSpace(path)
	evMu.Unlock()
}

func resolveEverythingDLLPath() string {
	if p := strings.TrimSpace(os.Getenv("DIRMAP_EVERYTHING_DLL")); p != "" {
		return p
	}
	if evConfigDLLPath != "" {
		return evConfigDLLPath
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "lib", "Everything64.dll")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return defaultEverythingDLLPath
}

func ensureEverythingDLLLocked() {
	path := resolveEverythingDLLPath()
	if evDLL != nil && evLoadedPath == path {
		return
	}
	evLoadedPath = path
	evDLL = windows.NewLazyDLL(path)
	pSetSearch = evDLL.NewProc("Everything_SetSearchW")
	pSetRequestFlags = evDLL.NewProc("Everything_SetRequestFlags")
	pSetMax = evDLL.NewProc("Everything_SetMax")
	pQuery = evDLL.NewProc("Everything_QueryW")
	pGetNumResults = evDLL.NewProc("Everything_GetNumResults")
	pGetResultFileName = evDLL.NewProc("Everything_GetResultFileNameW")
	pGetResultPath = evDLL.NewProc("Everything_GetResultPathW")
	pGetResultSize = evDLL.NewProc("Everything_GetResultSize")
	pGetLastError = evDLL.NewProc("Everything_GetLastError")
}

// EverythingStatus 描述 Everything 存在后端的健康状态。
type EverythingStatus struct {
	OK        bool   `json:"ok"`
	Available bool   `json:"available"`
	DLLPath   string `json:"dll_path"`
	Error     string `json:"error,omitempty"`
}

// EverythingHealth 检测 Everything DLL 加载与 IPC 连通性（只读探针）。
func EverythingHealth() EverythingStatus {
	evMu.Lock()
	defer evMu.Unlock()

	ensureEverythingDLLLocked()
	st := EverythingStatus{DLLPath: evLoadedPath}
	if err := evDLL.Load(); err != nil {
		st.Error = fmt.Sprintf("加载 Everything64.dll 失败: %v", err)
		return st
	}
	sp, err := windows.UTF16PtrFromString("README.md")
	if err != nil {
		st.Error = err.Error()
		return st
	}
	pSetSearch.Call(uintptr(unsafe.Pointer(sp)))
	pSetRequestFlags.Call(0x00000001)
	pSetMax.Call(1)
	r, _, _ := pQuery.Call(1)
	if r == 0 {
		code, _, _ := pGetLastError.Call()
		if code == 2 {
			st.Error = "Everything IPC 不可用：需在用户会话运行 Everything 托盘/界面实例"
		} else {
			st.Error = fmt.Sprintf("Everything 查询失败，错误码 %d", code)
		}
		return st
	}
	st.OK = true
	st.Available = true
	return st
}

// ptr 是 Everything DLL 返回的原生内存指针（非 Go 堆，DLL 持有且在迭代期间有效），
// 故 uintptr→unsafe.Pointer 转换是有意的；go vet 的 unsafeptr 提示对此 interop 场景为误报。
func utf16From(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr)))
}

// EverythingSearch 调 Everything SDK。IPC 走用户会话里的 Everything 窗口
// （EVERYTHING_TASKBAR_NOTIFICATION），仅装后台服务（Session 0）不够，必须有托盘/界面实例在跑。
// 请求 FILE_NAME|PATH|SIZE。Everything DLL 内部使用全局静态状态，需互斥锁串行访问。
func EverythingSearch(query string, limit int) ([]FileHit, error) {
	evMu.Lock()
	defer evMu.Unlock()

	ensureEverythingDLLLocked()
	if err := evDLL.Load(); err != nil {
		return nil, fmt.Errorf("加载 Everything64.dll 失败: %w", err)
	}
	if limit <= 0 {
		limit = 50
	}
	sp, err := windows.UTF16PtrFromString(query)
	if err != nil {
		return nil, err
	}
	pSetSearch.Call(uintptr(unsafe.Pointer(sp)))
	pSetRequestFlags.Call(0x00000001 | 0x00000002 | 0x00000010)
	pSetMax.Call(uintptr(limit))
	r, _, _ := pQuery.Call(1)
	if r == 0 {
		code, _, _ := pGetLastError.Call()
		if code == 2 {
			return nil, fmt.Errorf("Everything IPC 不可用：需在本机用户会话启动 Everything 托盘/界面（Everything.exe -startup），仅后台服务不够")
		}
		return nil, fmt.Errorf("Everything 查询失败，错误码 %d", code)
	}
	n, _, _ := pGetNumResults.Call()
	out := make([]FileHit, 0, n)
	for i := uintptr(0); i < n; i++ {
		np, _, _ := pGetResultFileName.Call(i)
		pp, _, _ := pGetResultPath.Call(i)
		name := utf16From(np)
		path := strings.TrimSuffix(utf16From(pp), `\`)
		var size int64
		pGetResultSize.Call(i, uintptr(unsafe.Pointer(&size)))
		out = append(out, FileHit{Path: path + `\` + name, Name: name, Size: size})
	}
	return out, nil
}