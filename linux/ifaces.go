package main

// Which network adapters a connection may use. A server with containers has hundreds: one for every container and
// every network of them, each with addresses nobody outside can reach. Offering them all made the first message
// so big that the server refused it (HTTP 413), and the viewer waited for an answer that never came.

import (
	"net"
	"sort"
	"strings"
	"sync"
)

const (
	mostIfaces = 8
	mostIPs    = 24 // an adapter can have hundreds of addresses too
)

var (
	overlayNames = []string{"tailscale", "zerotier"} // anywhere in the name
	innerNames   = []string{"veth", "docker", "br-", "cni", "flannel", "cali", "cilium", "lxc", "lxd", "incus", "podman", "kube", "virbr", "vnet", "vmnet", "tap", "dummy"}
)

type iface struct {
	name string
	idx  int
	way  bool // the way to the internet leads over it
}

// pickIfaces leaves out what only leads to containers, and never offers more than a handful.
func pickIfaces(all []iface, overlay bool) map[string]bool {
	var good, rest []iface
next:
	for _, i := range all {
		n := strings.ToLower(i.name)
		for _, o := range overlayNames {
			if strings.Contains(n, o) && !overlay {
				continue next
			}
		}
		for _, o := range innerNames {
			if strings.HasPrefix(n, o) && !i.way {
				rest = append(rest, i)
				continue next
			}
		}
		good = append(good, i)
	}
	if len(good) == 0 {
		good = rest
	}
	sort.SliceStable(good, func(a, b int) bool {
		if good[a].way != good[b].way {
			return good[a].way
		}
		return good[a].idx < good[b].idx
	})
	use := map[string]bool{}
	for k, i := range good {
		if k < mostIfaces {
			use[i.name] = true
		}
	}
	return use
}

// ways returns the filters for a connection: which adapters, and which of their addresses.
func ways(overlay bool) (func(string) bool, func(net.IP) bool) {
	use, first := usableIfaces(overlay)
	var mu sync.Mutex
	return func(name string) bool { return use == nil || use[name] }, func(ip net.IP) bool {
		if !usableIP(ip) || !overlay && isCGNAT(ip) {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		k := ip.String()
		if !first[k] && len(first) < mostIPs {
			first[k] = true
		}
		return first[k]
	}
}

// usableIfaces asks the system. nil means it couldn't say: then nothing is left out. The second list is this
// machine's address towards the internet.
func usableIfaces(overlay bool) (map[string]bool, map[string]bool) {
	way := map[string]bool{}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, way
	}
	for _, to := range []string{"1.1.1.1:53", "[2606:4700:4700::1111]:53"} { // sends nothing, only asks for the route
		if c, err := net.Dial("udp", to); err == nil {
			way[c.LocalAddr().(*net.UDPAddr).IP.String()] = true
			c.Close()
		}
	}
	var all []iface
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := i.Addrs()
		x := iface{name: i.Name, idx: i.Index}
		usable := false
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok {
				usable = usable || usableIP(n.IP)
				x.way = x.way || way[n.IP.String()]
			}
		}
		if usable {
			all = append(all, x)
		}
	}
	if use := pickIfaces(all, overlay); len(use) > 0 {
		return use, way
	}
	return nil, way
}

// usableIP: an address that starts with fe80 is only good together with the name of the adapter, which no browser knows.
func usableIP(ip net.IP) bool { return ip.To4() != nil || !ip.IsLinkLocalUnicast() }
