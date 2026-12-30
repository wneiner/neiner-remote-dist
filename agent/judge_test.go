package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func find(fs []finding, k string) *finding {
	for i := range fs {
		if fs[i].Key == k {
			return &fs[i]
		}
	}
	return nil
}

func TestJudge(t *testing.T) {
	want := func(name string, f facts, key, level, title, fix string) {
		t.Helper()
		g := find(judge(f), key)
		if level == "" {
			if g != nil {
				t.Errorf("%s: said %q, should have kept quiet", name, g.Title)
			}
			return
		}
		if g == nil {
			t.Errorf("%s: said nothing", name)
		} else if g.Level != level || !strings.Contains(g.Title, title) || g.Fix != fix {
			t.Errorf("%s: got %+v", name, *g)
		}
	}
	win := func(s string) (f facts) {
		if err := json.Unmarshal([]byte(s), &f.Win); err != nil {
			t.Fatal(err)
		}
		return
	}
	hw := func(s string) (f facts) {
		if err := json.Unmarshal([]byte(s), &f.Hw); err != nil {
			t.Fatal(err)
		}
		return
	}
	prn := func(s string) (f facts) {
		if err := json.Unmarshal([]byte(s), &f.Prn); err != nil {
			t.Fatal(err)
		}
		return
	}
	drive := func(l string, free, total float64) facts { return facts{Drives: []driveFact{{l, free, total}}} }
	want("big and roomy", drive("C", 400, 1800), "disk-C", "ok", "has room", "")
	want("small and roomy", drive("C", 30, 118), "disk-C", "ok", "has room", "")
	want("filling up", drive("C", 15, 118), "disk-C", "warn", "getting full", "cleanup")
	want("huge and filling up", drive("C", 50, 1800), "disk-C", "warn", "getting full", "cleanup")
	want("almost full", drive("C", 3, 118), "disk-C", "bad", "almost full", "cleanup")
	want("almost full, big", drive("C", 18, 1800), "disk-C", "bad", "almost full", "cleanup")
	want("second drive, no fix", drive("D", .4, 900), "disk-D", "bad", "almost full", "")
	want("recovery partition", drive("E", .1, .5), "disk-E", "", "", "")
	want("up a long time", facts{UptimeD: 40}, "restart", "warn", "hasn't restarted in 5 weeks", "reboot")
	want("update waiting", win(`{"reboot":true}`), "restart", "warn", "waiting for a restart", "reboot")
	want("fresh", facts{UptimeD: .3}, "restart", "ok", "less than a day ago", "")
	want("no update info", win(`{"wu":null}`), "updates", "", "", "")
	want("current", win(`{"wu":9}`), "updates", "ok", "up to date", "")
	want("behind", win(`{"wu":75}`), "updates", "warn", "in 2 months", "wuscan")
	want("far behind", win(`{"wu":400}`), "updates", "bad", "in 13 months", "wuscan")
	want("no Defender info at all", win(`{}`), "virus", "", "", "")
	want("Defender good", win(`{"mp":{"on":true,"rt":true,"age":1}}`), "virus", "ok", "on and current", "")
	want("Defender took this app before", win(`{"mp":{"on":true,"rt":true,"age":1},"own":2,"spared":false}`), "spared", "warn", "taken neiner//remote for malware", "")
	want("Defender leaves this app alone", win(`{"mp":{"on":true,"rt":true,"age":1},"own":2,"spared":true}`), "spared", "", "", "")
	want("Defender paused", win(`{"mp":{"on":true,"rt":false,"age":1}}`), "virus", "bad", "turned off", "avon")
	want("Defender off, Norton on", win(`{"mp":{"on":false,"rt":false,"age":0},"av":["Norton 360"]}`), "virus", "ok", "Protected by Norton 360", "")
	want("nothing on", win(`{"mp":{"on":false,"rt":false,"age":0},"av":[]}`), "virus", "bad", "No virus protection", "avon")
	want("old definitions", win(`{"mp":{"on":true,"rt":true,"age":30}}`), "virus", "warn", "out of date", "avupdate")
	want("never had definitions", win(`{"mp":{"on":true,"rt":true,"age":65535}}`), "virus", "ok", "", "")
	want("threat", win(`{"mp":{"on":true,"rt":true,"age":1},"threats":["Trojan:Win32/X"]}`), "virus", "bad", "harmful", "avscan")
	want("firewall", win(`{"fw":["Public"]}`), "firewall", "warn", "firewall is off", "firewall")
	want("blue screens", win(`{"bsod":2,"power":3}`), "crash", "bad", "crashed twice", "")
	want("power cuts", win(`{"power":1}`), "crash", "warn", "once", "")
	want("crashing app", win(`{"apps":[{"n":"OUTLOOK.EXE","c":5}]}`), "apps", "warn", "OUTLOOK.EXE keeps", "")
	want("app crashed once", win(`{"apps":[{"n":"a.exe","c":1}]}`), "apps", "", "", "")
	want("failing drive", hw(`{"n":1,"disks":[{"n":"WD","h":"Warning"}]}`), "drive", "bad", "failing", "")
	want("drive that won't say", hw(`{"n":1,"disks":[{"n":"Virtual","h":"Unknown"}]}`), "drive", "ok", "don't say", "")
	want("worn battery", hw(`{"n":1,"bat":31}`), "battery", "warn", "worn out", "")
	want("no battery", hw(`{"n":1}`), "battery", "", "", "")
	want("stuck jobs", prn(`{"jobs":3}`), "printer", "warn", "3 print jobs stuck", "spooler")
	want("printer off", prn(`{"prn":{"n":"HP Envy","off":true,"st":0}}`), "printer", "warn", "offline", "")
	want("no paper", prn(`{"prn":{"n":"HP Envy","off":false,"st":4}}`), "printer", "warn", "HP Envy: out of paper", "")
	want("jam", prn(`{"prn":{"n":"HP Envy","off":false,"st":8}}`), "printer", "warn", "paper jam", "")
	want("low toner is fine", prn(`{"prn":{"n":"HP Envy","off":false,"st":5}}`), "printer", "ok", "ready", "")
	want("PDF printer", prn(`{"prn":{"n":"Microsoft Print to PDF","off":true,"st":0}}`), "printer", "", "", "")
	want("no printer", prn(`{}`), "printer", "", "", "")
	sk := func(v float64) facts { return facts{Skew: &v} }
	want("clock fine", sk(-20), "clock", "ok", "right", "")
	want("clock an hour off", sk(-7300), "clock", "warn", "wrong", "clock")
	want("weak Wi-Fi", facts{NetTry: 5, NetMs: 40, WiFi: 30}, "internet", "warn", "weak", "")
	want("dropping", facts{NetTry: 5, NetFail: 2, NetMs: 40}, "internet", "warn", "drops out", "")
	want("good", facts{NetTry: 5, NetMs: 28}, "internet", "ok", "good", "")

	want("a part that never answered", hw(`{"n":1}`), "missed", "warn", "couldn't be checked", "")
	all := win(`{}`)
	json.Unmarshal([]byte(`{"n":1}`), &all.Hw)
	json.Unmarshal([]byte(`{}`), &all.Prn)
	want("all parts answered", all, "missed", "", "", "")

	fs := judge(win(`{"wu":400,"reboot":true,"bsod":0}`))
	if fs[0].Level != "bad" || fs[1].Level != "warn" || fs[len(fs)-1].Level != "ok" {
		t.Errorf("worst first: %+v", fs)
	}
	if g := find(judge(sk(-7300)), "clock"); !strings.Contains(g.More, "2 hours behind") {
		t.Error(g.More)
	}
	for _, s := range []string{`{"wu":-1}`, `{"apps":[{"n":"","c":9}]}`} {
		judge(win(s))
	}
}
