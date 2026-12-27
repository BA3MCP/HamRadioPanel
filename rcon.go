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
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

// RconClient 是最小可用的 RCON 客户端，只用于发命令与取回显。
type RconClient struct {
	addr string
	pass string
	conn net.Conn
	next int32
}

func NewRcon(addr, pass string) *RconClient {
	return &RconClient{addr: addr, pass: pass, next: 1}
}

func (r *RconClient) dial() error {
	if r.conn != nil {
		return nil
	}
	c, err := net.DialTimeout("tcp", r.addr, 3*time.Second)
	if err != nil {
		return err
	}
	r.conn = c
	if err := r.write(3, r.pass); err != nil {
		r.Close()
		return err
	}
	c.SetReadDeadline(time.Now().Add(4 * time.Second))
	id, _, body, err := r.read()
	if err != nil {
		r.Close()
		return err
	}
	if id == -1 {
		r.Close()
		return errors.New("RCON 密码错误")
	}
	_ = body
	c.SetReadDeadline(time.Time{})
	return nil
}

func (r *RconClient) Close() {
	if r.conn != nil {
		r.conn.Close()
		r.conn = nil
	}
}

func (r *RconClient) write(kind int32, body string) error {
	var buf []byte
	id := r.next
	r.next++
	var head [8]byte
	binary.LittleEndian.PutUint32(head[0:], uint32(id))
	binary.LittleEndian.PutUint32(head[4:], uint32(kind))
	buf = append(buf, head[:]...)
	buf = append(buf, body...)
	buf = append(buf, 0, 0)
	var pkt []byte
	var ln [4]byte
	binary.LittleEndian.PutUint32(ln[:], uint32(len(buf)))
	pkt = append(pkt, ln[:]...)
	pkt = append(pkt, buf...)
	_, err := r.conn.Write(pkt)
	return err
}

func (r *RconClient) read() (int32, int32, string, error) {
	var lnb [4]byte
	if _, err := io.ReadFull(r.conn, lnb[:]); err != nil {
		return 0, 0, "", err
	}
	n := int32(binary.LittleEndian.Uint32(lnb[:]))
	if n < 10 || n > 4*1024*1024 {
		return 0, 0, "", errors.New("RCON 包长度异常")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r.conn, body); err != nil {
		return 0, 0, "", err
	}
	id := int32(binary.LittleEndian.Uint32(body[0:4]))
	kind := int32(binary.LittleEndian.Uint32(body[4:8]))
	text := string(body[8 : len(body)-2])
	return id, kind, text, nil
}

// Cmd 发一条命令，尽量把分片回显拼起来。
func (r *RconClient) Cmd(cmd string) (string, error) {
	if err := r.dial(); err != nil {
		return "", err
	}
	if err := r.write(2, cmd); err != nil {
		r.Close()
		return "", err
	}
	r.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer r.conn.SetReadDeadline(time.Time{})
	out := ""
	for {
		id, kind, body, err := r.read()
		if err != nil {
			r.Close()
			return out, err
		}
		_ = id
		_ = kind
		out += body
		if len(body) < 4000 {
			break
		}
	}
	return out, nil
}
