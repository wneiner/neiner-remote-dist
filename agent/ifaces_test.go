package main

import (
	"fmt"
	"net"
	"testing"
)

func TestPickIfaces(t *testing.T) {
	names := func(m map[string]bool) string { return fmt.Sprint(m) }
	server := []iface{{"docker0", 3, false}, {"tailscale0", 4, false}}
	for i := 0; i < 300; i++ {
		server = append(server, iface{fmt.Sprintf("br-%x", 4096+i), 10 + 2*i, false}, iface{fmt.Sprintf("veth%x", 4096+i), 11 + 2*i, false})
	}
	server = append(server, iface{"eth0", 2, true})
	if got := pickIfaces(server, false); names(got) != "map[eth0:true]" {
		t.Error("a server full of containers:", got)
	}
	if got := pickIfaces(server, true); names(got) != "map[eth0:true tailscale0:true]" {
		t.Error("with the overlay switched on:", got)
	}
	if got := pickIfaces([]iface{{"br-lan", 5, true}, {"veth1", 6, false}}, false); names(got) != "map[br-lan:true]" {
		t.Error("the way out counts more than the name:", got)
	}
	if got := pickIfaces([]iface{{"docker0", 5, false}}, false); names(got) != "map[docker0:true]" {
		t.Error("nothing else there: better that than nothing:", got)
	}
	var many []iface
	for i := 0; i < 40; i++ {
		many = append(many, iface{fmt.Sprintf("Ethernet %d", i), i + 1, i == 33})
	}
	if got := pickIfaces(many, false); len(got) != mostIfaces || !got["Ethernet 33"] {
		t.Error("forty real ones:", got)
	}
	if got := pickIfaces([]iface{{"vEthernet (External)", 9, true}, {"Wi-Fi", 3, false}}, false); len(got) != 2 {
		t.Error("the virtual switch of Hyper-V holds the PC's real address:", got)
	}
	if usableIP(net.ParseIP("fe80::1")) || !usableIP(net.ParseIP("192.168.1.5")) || !usableIP(net.ParseIP("2605::1")) || !usableIP(net.ParseIP("169.254.1.1")) {
		t.Error("usableIP")
	}
}

func TestWays(t *testing.T) {
	_, ip := ways(false)
	n := 0
	for r := 0; r < 2; r++ { // it's asked more than once about the same address
		n = 0
		for i := 0; i < 700; i++ {
			if ip(net.IPv4(10, 9, byte(i>>8), byte(i))) {
				n++
			}
		}
	}
	if n < 20 || n > mostIPs {
		t.Errorf("%d of 700 addresses", n)
	}
	if ip(net.ParseIP("100.100.1.1")) || ip(net.ParseIP("fe80::5")) {
		t.Error("dead ends")
	}
}
