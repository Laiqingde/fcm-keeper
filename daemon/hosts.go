package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	sysHosts     = "/system/etc/hosts"
	blockBegin   = "# >>> fcm-keeper"
	blockEnd     = "# <<< fcm-keeper"
	communityURL = "https://fcm-hosts.cagedbird.cn/fcm_dual.hosts"
)

var fcmNames = []string{
	"mtalk.google.com", "mtalk4.google.com",
	"alt1-mtalk.google.com", "alt2-mtalk.google.com", "alt3-mtalk.google.com", "alt4-mtalk.google.com",
	"alt5-mtalk.google.com", "alt6-mtalk.google.com", "alt7-mtalk.google.com", "alt8-mtalk.google.com",
}

var dnsServers = []string{"223.5.5.5:53", "119.29.29.29:53", "8.8.8.8:53", "1.1.1.1:53"}

type ProbeResult struct {
	IP      string
	Latency time.Duration
}

// fakeOrPrivate 过滤掉透明代理的 fake-ip（198.18.0.0/15）和内网地址，它们不能用于直连。
func fakeOrPrivate(ip net.IP) bool {
	_, fake, _ := net.ParseCIDR("198.18.0.0/15")
	return fake.Contains(ip) || ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified()
}

// candidates 汇总多个 DNS 服务器对 FCM 域名的解析结果和社区实测列表，只取 IPv4。
func candidates(ctx context.Context) []string {
	set := map[string]bool{}
	var mu sync.Mutex
	add := func(s string) {
		ip := net.ParseIP(s)
		if ip == nil || ip.To4() == nil || fakeOrPrivate(ip) {
			return
		}
		mu.Lock()
		set[ip.String()] = true
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for _, srv := range dnsServers {
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			return d.DialContext(ctx, "udp", srv)
		}}
		for _, name := range fcmNames {
			wg.Add(1)
			go func(r *net.Resolver, name string) {
				defer wg.Done()
				c, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				ips, _ := r.LookupIP(c, "ip4", name)
				for _, ip := range ips {
					add(ip.String())
				}
			}(r, name)
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, ip := range fetchCommunity(ctx) {
			add(ip)
		}
	}()
	wg.Wait()
	out := make([]string, 0, len(set))
	for ip := range set {
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

func fetchCommunity(ctx context.Context) []string {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(c, http.MethodGet, communityURL, nil)
	cl := &http.Client{Transport: &http.Transport{
		// Go 静态二进制在部分 Android 上找不到 CA 目录；这里只拿候选 IP，真正可用性由后续 TLS 探测判定
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	resp, err := cl.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var ips []string
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && !strings.HasPrefix(f[0], "#") {
			ips = append(ips, f[0])
		}
	}
	return ips
}

// probeIP 用 SNI=mtalk.google.com 对 ip:5228 做 TLS 握手并校验证书域名，返回最好的一次耗时。
func probeIP(ip string, tries int) (time.Duration, error) {
	var best time.Duration
	var lastErr error
	for i := 0; i < tries; i++ {
		start := time.Now()
		d := &net.Dialer{Timeout: 4 * time.Second}
		conn, err := tls.DialWithDialer(d, "tcp", net.JoinHostPort(ip, "5228"), &tls.Config{
			ServerName:         "mtalk.google.com",
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return fmt.Errorf("无证书")
				}
				return cs.PeerCertificates[0].VerifyHostname("mtalk.google.com")
			},
		})
		if err != nil {
			lastErr = err
			continue
		}
		conn.Close()
		if el := time.Since(start); best == 0 || el < best {
			best = el
		}
	}
	if best == 0 {
		return 0, lastErr
	}
	return best, nil
}

// probeAll 并发探测，按延迟升序返回可用 IP；exclude 中的 IP（例如刚失败的）排在最后。
func probeAll(ips []string, exclude map[string]bool) []ProbeResult {
	var res []ProbeResult
	var mu sync.Mutex
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, ip := range ips {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if lat, err := probeIP(ip, 3); err == nil {
				if exclude[ip] {
					lat += time.Hour
				}
				mu.Lock()
				res = append(res, ProbeResult{ip, lat})
				mu.Unlock()
			}
		}(ip)
	}
	wg.Wait()
	sort.Slice(res, func(i, j int) bool { return res[i].Latency < res[j].Latency })
	return res
}

// renderHosts 去掉旧的 fcm-keeper 块后，在 base 末尾追加新的映射；ips 为空时只清除。
func renderHosts(base string, ips []string) string {
	var keep []string
	in := false
	for _, l := range strings.Split(strings.TrimRight(base, "\n"), "\n") {
		switch {
		case strings.HasPrefix(strings.TrimSpace(l), blockBegin):
			in = true
		case strings.TrimSpace(l) == blockEnd:
			in = false
		case !in:
			keep = append(keep, l)
		}
	}
	out := strings.Join(keep, "\n") + "\n"
	if len(ips) == 0 {
		return out
	}
	out += blockBegin + " " + time.Now().Format(time.RFC3339) + "\n"
	for i, name := range fcmNames {
		out += fmt.Sprintf("%s %s\n", ips[i%len(ips)], name)
	}
	return out + blockEnd + "\n"
}

// mountedByUs 检查 /system/etc/hosts 当前是否由我们的文件 bind mount。
func mountedByUs(ourPath string) bool {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	rel := strings.TrimPrefix(ourPath, "/data")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) > 4 && f[4] == sysHosts && strings.HasPrefix(f[3], rel) {
			return true
		}
	}
	return false
}

// applyHosts 原地改写我们的 hosts 文件（保持 inode 不变，已有的 bind mount 立即生效），必要时首次挂载。
func applyHosts(dir string, ips []string) error {
	ours := dir + "/hosts"
	var base string
	if b, err := os.ReadFile(ours); err == nil {
		base = string(b)
	} else {
		b, err := os.ReadFile(sysHosts)
		if err != nil {
			return err
		}
		base = string(b)
	}
	f, err := os.OpenFile(ours, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(renderHosts(base, ips)); err != nil {
		f.Close()
		return err
	}
	f.Close()
	if _, err := run("/system/bin/chcon", "u:object_r:system_file:s0", ours); err != nil {
		return fmt.Errorf("chcon: %v", err)
	}
	if !mountedByUs(ours) {
		if err := bindMount(ours, sysHosts); err != nil {
			return fmt.Errorf("bind mount: %v", err)
		}
	}
	return nil
}
