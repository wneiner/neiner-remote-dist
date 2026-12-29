package main

// Can this PC be woken over the network? What a checkup finds out about that, and what it says. Free of Windows
// calls, like judge.go.

import "strings"

type nicFact struct {
	Mac   string `json:"mac"`
	Name  string `json:"n"`
	Up    bool   `json:"up"`
	WiFi  bool   `json:"wifi"`
	USB   bool   `json:"usb"`
	Magic string `json:"magic"` // Enabled, Disabled or Unsupported
	Armed *bool  `json:"armed"` // may this device wake the PC
}

type wakeFact struct {
	Nics []nicFact `json:"nics"`
	Fast bool      `json:"fast"` // fast startup: "shut down" is then a kind of sleep most network cards don't wake from
	VM   bool      `json:"vm"`
	Bat  bool      `json:"bat"`
}

// wakeInfo goes to the dashboard with the PC's other facts.
type wakeInfo struct {
	Macs []string `json:"macs,omitempty"` // cards that could hear the call, the likeliest first
	Why  string   `json:"why,omitempty"`  // what stands in the way: vm, wifi, usb, off
}

func judgeWake(w *wakeFact) (i wakeInfo, fs []finding) {
	if w == nil || len(w.Nics) == 0 {
		return
	}
	var good, usb []nicFact
	for _, n := range w.Nics {
		n.Mac = strings.ToLower(strings.ReplaceAll(n.Mac, "-", ":"))
		if len(n.Mac) != 17 || n.WiFi || !n.Up {
			continue
		}
		if n.USB {
			usb = append(usb, n)
		} else {
			good = append(good, n)
		}
	}
	for _, n := range append(append([]nicFact{}, good...), usb...) {
		if len(i.Macs) < 3 {
			i.Macs = append(i.Macs, n.Mac)
		}
	}
	add := func(level, title, more, fix string) { fs = append(fs, finding{"wake", level, title, more, fix}) }
	switch {
	case w.VM:
		i.Why = "vm"
		return
	case len(good) > 0:
		n := good[0]
		if strings.EqualFold(n.Magic, "Unsupported") {
			i.Why = "off"
			add("ok", "It can't be woken from here", "Its network card doesn't know how.", "")
			return
		}
		if strings.EqualFold(n.Magic, "Disabled") || n.Armed != nil && !*n.Armed || w.Fast {
			i.Why = "off"
			level := "warn"
			if w.Bat {
				level = "ok" // a laptop gets carried around: nobody counts on waking it
			}
			add(level, "Wake it up isn't set up on this PC", "Windows is set so that it doesn't listen while it is off or asleep.", "wake")
			return
		}
		add("ok", "It can be woken from here", "Another PC of yours at the same place has to be on. From fully off, the PC's own setup (BIOS) has to allow it too.", "")
	case len(usb) > 0:
		i.Why = "usb"
		add("ok", "It probably can't be woken from here", "It is on the network through a plug-in USB adapter, and those lose their power when the PC is off or asleep. A cable into the PC's own network port would do it.", "")
	default:
		i.Why = "wifi"
		if !w.Bat {
			add("ok", "It probably can't be woken from here", "It is on Wi-Fi. Waking works over a network cable.", "")
		}
	}
	return
}
