//go:build windows

// Copyright 2026 BA3MCP
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procDiskFree      = kernel32.NewProc("GetDiskFreeSpaceExW")
)

// freeSpace 返回该目录所在盘的剩余字节数。
func freeSpace(dir string) int64 {
	if dir == "" || !filepath.IsAbs(dir) {
		dir, _ = filepath.Abs(".")
	}
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0
	}
	var freeAvail, total, totalFree uint64
	r, _, _ := procDiskFree.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)))
	if r == 0 {
		return 0
	}
	return int64(freeAvail)
}

// javaFromRegistry 从注册表捞 Java 安装路径，失败就返回空。
func javaFromRegistry() []string {
	var out []string
	queries := [][]string{
		{"reg", "query", `HKLM\SOFTWARE\JavaSoft\JDK`, "/s", "/v", "JavaHome"},
		{"reg", "query", `HKLM\SOFTWARE\JavaSoft\Java Development Kit`, "/s", "/v", "JavaHome"},
		{"reg", "query", `HKLM\SOFTWARE\Eclipse Adoptium`, "/s", "/v", "Path"},
		{"reg", "query", `HKLM\SOFTWARE\Microsoft\JDK`, "/s", "/v", "Path"},
	}
	for _, q := range queries {
		c := exec.Command(q[0], q[1:]...)
		hideWindow(c)
		o, err := c.Output()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(o), "\n") {
			if !strings.Contains(line, "REG_") {
				continue
			}
			fields := strings.SplitN(strings.TrimSpace(line), "REG_SZ", 2)
			if len(fields) != 2 {
				continue
			}
			root := strings.TrimSpace(fields[1])
			if root == "" {
				continue
			}
			out = append(out, filepath.Join(root, "bin", "java.exe"))
		}
	}
	return out
}

// javaDirs 扫常见安装目录与启动器自带运行时。
func javaDirs() []string {
	var out []string
	roots := []string{
		`C:\Program Files\Java`,
		`C:\Program Files\Eclipse Adoptium`,
		`C:\Program Files\Microsoft`,
		`C:\Program Files\Amazon Corretto`,
		`C:\Program Files\BellSoft`,
		`C:\Program Files (x86)\Java`,
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		roots = append(roots, filepath.Join(la, "Programs"))
	}
	for _, root := range roots {
		ents, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.IsDir() || !strings.Contains(strings.ToLower(e.Name()), "j") {
				continue
			}
			out = append(out, filepath.Join(root, e.Name(), "bin", "java.exe"))
		}
		out = append(out, filepath.Join(root, "bin", "java.exe"))
	}
	// 启动器自带运行时：.minecraft\runtime\<组件>\<平台>\<版本>\bin\java.exe
	appdata := os.Getenv("APPDATA")
	if appdata != "" {
		runtime := filepath.Join(appdata, ".minecraft", "runtime")
		filepath.Walk(runtime, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil {
				return nil
			}
			if !info.IsDir() && strings.EqualFold(info.Name(), "java.exe") {
				out = append(out, p)
			}
			if len(out) > 60 {
				return filepath.SkipAll
			}
			return nil
		})
	}
	return out
}

func hideWindow(cmd *exec.Cmd) {
	// CREATE_NO_WINDOW 保证控制台子进程不新建窗口，CREATE_NEW_PROCESS_GROUP 让停止时能整组发信号。
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x00000200}
}

// hiddenCmd 造一个不会弹黑框的命令。
func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	hideWindow(c)
	return c
}

// killTree 连同 java 子进程一起结束。
func killTree(pid int) {
	hiddenCmd("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run()
}

// memKB 用 tasklist 取进程占用，失败返回 0。
func memKB(pid int) int {
	o, err := hiddenCmd("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return 0
	}
	line := strings.TrimSpace(string(o))
	if line == "" || strings.HasPrefix(strings.ToLower(line), "info:") {
		return 0
	}
	parts := strings.Split(line, `","`)
	if len(parts) < 5 {
		return 0
	}
	mem := strings.Trim(parts[4], `" `)
	mem = strings.ReplaceAll(mem, ",", "")
	mem = strings.ReplaceAll(mem, " K", "")
	mem = strings.ReplaceAll(mem, "\u00a0K", "")
	v, _ := strconv.Atoi(strings.TrimSpace(mem))
	return v
}

func openBrowser(url string) {
	exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// diskFreeTotal 返回剩余与总容量。
func diskFreeTotal(dir string) (int64, int64) {
	k := kernel32.NewProc("GetDiskFreeSpaceExW")
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0
	}
	var free, total, avail int64
	r, _, _ := k.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&free)))
	if r == 0 {
		return 0, 0
	}
	return free, total
}

// portOpen 看这个端口是不是已经在监听。
func portOpen(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// shellForScript 用 cmd 跑批处理。
func shellForScript(script string) []string {
	return []string{"cmd", "/c", script}
}

// scriptExts 是批处理脚本的扩展名。
func scriptExts() []string { return []string{".bat", ".cmd"} }
