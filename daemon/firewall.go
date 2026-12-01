package main

import (
	"strings"
)

// 三星国行 GmsAlarmManager 在「未充电 + 访问不了 www.google.com」时，会把 GMS 放进
// semUidBPF 移动数据防火墙（iptables firewall_f → firewall_r REJECT），GMS 的 DNS 查询
// 和 MCS 连接都会被立即拒绝（日志表现为 Failed connection err:3）。内核没有 xt_owner，
// 无法按 uid 放行，所以按端口放行：DNS(53) 和 FCM 专用的 5228-5230。

const fwChain = "firewall_f"
const fwComment = "fcm-keeper"

var fwRules = [][]string{
	{"-p", "tcp", "--dport", "5228:5230"},
	{"-p", "udp", "--dport", "53"},
	{"-p", "tcp", "--dport", "53"},
}

func fwArgs(op string, rule []string) []string {
	a := []string{"-w", op, fwChain}
	if op == "-I" {
		a = append(a, "1")
	}
	a = append(a, rule...)
	return append(a, "-m", "comment", "--comment", fwComment, "-j", "RETURN")
}

// ensureFirewall 检查放行规则是否都在，缺的补上；返回补上的条数，链不存在时返回 -1。
func ensureFirewall() (int, error) {
	added := 0
	for _, bin := range []string{"/system/bin/iptables", "/system/bin/ip6tables"} {
		if _, err := run(bin, "-w", "-S", fwChain); err != nil {
			return -1, nil
		}
		for _, r := range fwRules {
			if _, err := run(bin, fwArgs("-C", r)...); err == nil {
				continue
			}
			if out, err := run(bin, fwArgs("-I", r)...); err != nil {
				return added, &fwError{bin, strings.TrimSpace(out)}
			}
			added++
		}
	}
	return added, nil
}

// clearFirewall 删除我们加的全部放行规则（可能重复插入过，删到删不动为止）。
func clearFirewall() int {
	n := 0
	for _, bin := range []string{"/system/bin/iptables", "/system/bin/ip6tables"} {
		for _, r := range fwRules {
			for i := 0; i < 10; i++ {
				if _, err := run(bin, fwArgs("-D", r)...); err != nil {
					break
				}
				n++
			}
		}
	}
	return n
}

type fwError struct{ bin, out string }

func (e *fwError) Error() string { return e.bin + ": " + e.out }
