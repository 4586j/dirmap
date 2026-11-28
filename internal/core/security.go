package core

import (
	"path/filepath"
	"strings"
)

// WriteRoots 是唯一允许写入的根目录。核心层强制，所有接入面继承。
var WriteRoots = []string{`D:\map`, `E:\map`}

// SensitivePaths 命中即标 sensitive：只索引元数据，绝不输出文件内容。
// 建议在本地私有 dirmap.json（已 .gitignore）中按需配置本机敏感路径；内置规则始终拦截任意 cookies.txt。
var SensitivePaths = []string{}

func norm(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return strings.ToLower(filepath.Clean(abs))
}

// resolveRealPath 在词法规范化基础上尽量解析符号链接/Junction。
// 若目标路径尚不存在，则对最近存在的父目录执行 EvalSymlinks 再拼回剩余段，
// 防止通过已存在父目录的符号链接逃出写白名单。
func resolveRealPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return norm(path)
	}
	abs = filepath.Clean(abs)
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return strings.ToLower(filepath.Clean(real))
	}

	cur := abs
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return strings.ToLower(abs)
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, real)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return strings.ToLower(filepath.Clean(filepath.Join(parts...)))
		}
	}
}

func withinRoot(p, root string) bool {
	sep := string(filepath.Separator)
	r := strings.TrimRight(root, sep)
	if r == "" {
		return p == root
	}
	return p == r || strings.HasPrefix(p, r+sep)
}

// IsSensitive 判断路径是否敏感（路径边界匹配，含任意 cookies.txt）。
func IsSensitive(path string) bool {
	p := norm(path)
	for _, s := range SensitivePaths {
		if withinRoot(p, norm(s)) {
			return true
		}
	}
	return strings.Contains(p, "cookies.txt")
}

// CanWrite 仅当路径（含符号链接解析后的真实路径）均落在 WriteRoots 之内才允许写。
func CanWrite(path string) bool {
	pLex := norm(path)
	pReal := resolveRealPath(path)
	for _, root := range WriteRoots {
		rLex := norm(root)
		rReal := resolveRealPath(root)
		if withinRoot(pLex, rLex) && withinRoot(pReal, rReal) {
			return true
		}
	}
	return false
}