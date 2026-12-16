//go:build !linux

package main

import "os/exec"

// 非 Linux 平台只用于本机跑单元测试。
func setProcAttr(*exec.Cmd) {}
