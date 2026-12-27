//go:build !windows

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
)

func freeSpace(dir string) int64 {
	if dir == "" {
		dir, _ = filepath.Abs(".")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		if err := syscall.Statfs(filepath.Dir(dir), &st); err != nil {
			return 0
		}
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

func javaFromRegistry() []string { return nil }

func javaDirs() []string {
	var out []string
	roots := []string{"/usr/lib/jvm", "/opt/java", "/opt/jdk"}
	for _, root := range roots {
		ents, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() {
				out = append(out, filepath.Join(root, e.Name(), "bin", "java"))
			}
		}
	}
	return out
}

func hideWindow(cmd *exec.Cmd) {}

// hiddenCmd 在非 Windows 上和普通命令一样。
func hiddenCmd(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

func killTree(pid int) {
	syscall.Kill(-pid, syscall.SIGKILL)
	syscall.Kill(pid, syscall.SIGKILL)
}

func memKB(pid int) int {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				v, _ := strconv.Atoi(f[1])
				return v
			}
		}
	}
	return 0
}

func openBrowser(url string) {
	exec.Command("xdg-open", url).Start()
}

func diskFreeTotal(dir string) (int64, int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize)
}

func portOpen(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func shellForScript(script string) []string {
	return []string{"sh", script}
}

func scriptExts() []string { return []string{".sh", ".bat", ".cmd"} }
