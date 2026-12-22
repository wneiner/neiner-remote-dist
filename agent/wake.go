//go:build windows

package main

// Waking a sleeping PC: it can't hear the internet, but any other PC of yours on the same
// network can send it the wake-up packet.

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

var (
	macMu  sync.Mutex
	macVal string
	macAt  time.Time
)

// primaryMAC is the hardware address of the network card this PC reaches the internet with.
func primaryMAC() string {
	macMu.Lock()
	defer macMu.Unlock()
	if time.Since(macAt) < 10*time.Minute {
		return macVal
	}
	macAt, macVal = time.Now(), ""
	c, err := net.Dial("udp4", "1.1.1.1:53") // picks the route; sends nothing
	if err != nil {
		return ""
	}
	defer c.Close()
	ip := c.LocalAddr().(*net.UDPAddr).IP
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) && len(i.HardwareAddr) == 6 {
				macVal = i.HardwareAddr.String()
			}
		}
	}
	return macVal
}

func wakePC(arg string) (string, error) {
	mac, err := net.ParseMAC(arg)
	if err != nil || len(mac) != 6 {
		return "", errors.New("bad hardware address")
	}
	pkt := append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(mac, 16)...)
	sent := 0
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&(net.FlagUp|net.FlagBroadcast|net.FlagLoopback) != net.FlagUp|net.FlagBroadcast {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil {
				continue
			}
			ip, m := n.IP.To4(), net.IP(n.Mask).To4()
			if m == nil {
				continue
			}
			bc := net.IPv4(ip[0]|^m[0], ip[1]|^m[1], ip[2]|^m[2], ip[3]|^m[3])
			c, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, &net.UDPAddr{IP: bc, Port: 9})
			if err != nil {
				continue
			}
			for k := 0; k < 3; k++ {
				if _, err := c.Write(pkt); err == nil {
					sent++
				}
				time.Sleep(100 * time.Millisecond)
			}
			c.Close()
		}
	}
	if sent == 0 {
		return "", errors.New("couldn't send the wake-up packet")
	}
	return fmt.Sprintf("sent %d wake-up packets for %s", sent, mac), nil
}
