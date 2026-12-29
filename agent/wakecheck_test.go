package main

import "testing"

func TestJudgeWake(t *testing.T) {
	yes, no := true, false
	pci := nicFact{Mac: "AA-BB-CC-00-11-22", Up: true, Magic: "Enabled", Armed: &yes}
	off, unarmed, usb, wifi := pci, pci, pci, pci
	off.Magic, unarmed.Armed, usb.USB, wifi.WiFi = "Disabled", &no, true, true
	usb.Mac = "6c-1f-f7-00-00-01"
	for _, c := range []struct {
		name string
		w    *wakeFact
		why  string
		macs int
		fix  string
	}{
		{"nothing known", nil, "", 0, ""},
		{"all set", &wakeFact{Nics: []nicFact{pci}}, "", 1, ""},
		{"switched off", &wakeFact{Nics: []nicFact{off}}, "off", 1, "wake"},
		{"not allowed", &wakeFact{Nics: []nicFact{unarmed}}, "off", 1, "wake"},
		{"fast startup", &wakeFact{Nics: []nicFact{pci}, Fast: true}, "off", 1, "wake"},
		{"plug-in adapter", &wakeFact{Nics: []nicFact{usb, wifi}}, "usb", 1, ""},
		{"both, the built-in one first", &wakeFact{Nics: []nicFact{usb, pci}}, "", 2, ""},
		{"Wi-Fi only", &wakeFact{Nics: []nicFact{wifi}}, "wifi", 0, ""},
		{"a virtual machine", &wakeFact{Nics: []nicFact{pci}, VM: true}, "vm", 1, ""},
	} {
		i, fs := judgeWake(c.w)
		fix := ""
		for _, f := range fs {
			fix += f.Fix
		}
		if i.Why != c.why || len(i.Macs) != c.macs || fix != c.fix {
			t.Errorf("%s: %+v %+v", c.name, i, fs)
		}
	}
	if i, _ := judgeWake(&wakeFact{Nics: []nicFact{usb, pci}}); i.Macs[0] != "aa:bb:cc:00:11:22" {
		t.Errorf("the built-in card should come first: %v", i.Macs)
	}
}
