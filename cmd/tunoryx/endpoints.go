package main

import (
	"net"
	"net/http"
	"net/netip"
	"sort"
)

func interfaceIPs() []netip.Addr {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []netip.Addr
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil {
				continue
			}
			ip := prefix.Addr().Unmap()
			if ip.IsGlobalUnicast() && !ip.IsLoopback() {
				ips = append(ips, ip)
			}
		}
	}
	return ips
}

func requestIP(r *http.Request) netip.Addr {
	if local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		if ip, ok := netip.AddrFromSlice(local.IP); ok {
			return ip.Unmap()
		}
	}
	return netip.Addr{}
}

func advertisedEndpoints(addr string, ips []netip.Addr, preferred netip.Addr) []string {
	out := []string{}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return out
	}
	bind, err := netip.ParseAddr(host)
	if err != nil {
		return out
	}
	bind = bind.Unmap()
	if !bind.IsUnspecified() {
		return []string{net.JoinHostPort(bind.String(), port)}
	}
	seen := map[netip.Addr]bool{}
	var candidates []netip.Addr
	for _, ip := range ips {
		ip = ip.Unmap()
		if ip.Is4() != bind.Is4() || !ip.IsGlobalUnicast() || ip.IsLoopback() || seen[ip] {
			continue
		}
		seen[ip] = true
		candidates = append(candidates, ip)
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if (a == preferred) != (b == preferred) {
			return a == preferred
		}
		if a.IsPrivate() != b.IsPrivate() {
			return a.IsPrivate()
		}
		return a.Less(b)
	})
	for _, ip := range candidates {
		out = append(out, net.JoinHostPort(ip.String(), port))
	}
	return out
}

func firstEndpoint(addresses []string) string {
	if len(addresses) > 0 {
		return addresses[0]
	}
	return ""
}

func interfaceHosts(ips []netip.Addr, preferred netip.Addr) []string {
	hosts := []string{}
	for _, bind := range []string{"0.0.0.0:0", "[::]:0"} {
		for _, endpoint := range advertisedEndpoints(bind, ips, preferred) {
			host, _, err := net.SplitHostPort(endpoint)
			if err == nil {
				hosts = append(hosts, host)
			}
		}
	}
	return hosts
}
