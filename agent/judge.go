package main

// What a checkup says about the facts it found, in words anyone can follow. Kept apart from
// the collecting (checkup.go) and free of Windows calls, so it can be tested anywhere.

import (
	"fmt"
	"sort"
	"strings"
)

type finding struct {
	Key   string `json:"k"`
	Level string `json:"s"` // bad, warn or ok
	Title string `json:"t"`
	More  string `json:"d,omitempty"`
	Fix   string `json:"fix,omitempty"` // what can be done about it from the dashboard
}

type driveFact struct {
	Letter      string
	Free, Total float64 // GB
}

type nameCount struct {
	N string `json:"n"`
	C int    `json:"c"`
}

// facts is everything a checkup looks at. Pointers and negative numbers mean "couldn't tell",
// and then nothing is said about it.
type facts struct {
	Drives  []driveFact
	MemPct  float64
	MemTop  []string
	UptimeD float64
	Skew    *float64 // seconds the PC's clock is ahead of the server's
	NetTry  int      // connections tried to the server, and how many failed
	NetFail int
	NetMs   float64
	WiFi    int // signal in percent, 0 on a cable

	Win *struct {
		WU     *float64 `json:"wu"` // days since Windows last installed an update
		Reboot bool     `json:"reboot"`
		Mp     *struct {
			On  bool `json:"on"`
			Rt  bool `json:"rt"`
			Age int  `json:"age"`
		} `json:"mp"`
		Av      []string    `json:"av"`     // other antivirus programs that are on
		Own     int         `json:"own"`    // how often Defender took this app for malware here
		Spared  bool        `json:"spared"` // Defender leaves the app's folder alone
		Threats []string    `json:"threats"`
		Fw      []string    `json:"fw"` // firewall profiles that are off
		Bsod    int         `json:"bsod"`
		Power   int         `json:"power"`
		Apps    []nameCount `json:"apps"`
	}
	Hw *struct {
		N     int `json:"n"`
		Disks []struct {
			N string `json:"n"`
			H string `json:"h"`
		} `json:"disks"`
		Bat *float64 `json:"bat"`
		Dev []string `json:"dev"`
	}
	Prn *struct {
		Prn *struct {
			N   string `json:"n"`
			Off bool   `json:"off"`
			St  int    `json:"st"`
		} `json:"prn"`
		Jobs int  `json:"jobs"`
		Down bool `json:"down"` // the print service should run and doesn't
	}
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func daysText(d float64) string {
	switch n := int(d + .5); {
	case d < 1:
		return "less than a day"
	case n < 14:
		return plural(n, "day")
	case n < 60:
		return plural(n/7, "week")
	case n < 730:
		return plural(n/30, "month")
	default:
		return plural(n/365, "year")
	}
}

func gb(v float64) string {
	switch {
	case v >= 1000:
		return fmt.Sprintf("%.1f TB", v/1024)
	case v >= 10:
		return fmt.Sprintf("%.0f GB", v)
	default:
		return fmt.Sprintf("%.1f GB", max(v, 0))
	}
}

func judge(f facts) []finding {
	var out []finding
	add := func(k, level, title, more, fix string) { out = append(out, finding{k, level, title, more, fix}) }

	for _, d := range f.Drives {
		if d.Total < 4 { // a recovery partition or a memory stick posing as a drive
			continue
		}
		room, k, fix := gb(d.Free)+" of "+gb(d.Total)+" free", "disk-"+d.Letter, ""
		if d.Letter == "C" {
			fix = "cleanup"
		}
		switch pct := d.Free / d.Total * 100; {
		case d.Letter == "C" && (d.Free < 5 || pct < 4 && d.Free < 20), d.Letter != "C" && d.Free < 1:
			add(k, "bad", "Drive "+d.Letter+": is almost full", room+". Windows gets slow and can't update when it runs out.", fix)
		case d.Letter == "C" && d.Free < 20 || pct < 8 && d.Free < 60:
			add(k, "warn", "Drive "+d.Letter+": is getting full", room, fix)
		default:
			add(k, "ok", "Drive "+d.Letter+": has room", room, "")
		}
	}

	reboot := f.Win != nil && f.Win.Reboot
	switch {
	case reboot:
		add("restart", "warn", "Windows is waiting for a restart", "An update finishes when the PC restarts. It last did "+daysText(f.UptimeD)+" ago.", "reboot")
	case f.UptimeD >= 21:
		add("restart", "warn", "It hasn't restarted in "+daysText(f.UptimeD), "A restart often clears up slowness and odd problems.", "reboot")
	default:
		add("restart", "ok", "Restarted "+daysText(f.UptimeD)+" ago", "", "")
	}

	if f.MemPct >= 92 {
		more := fmt.Sprintf("%.0f%% in use.", f.MemPct)
		if len(f.MemTop) > 0 {
			more += " Using the most: " + strings.Join(f.MemTop, ", ") + "."
		}
		add("memory", "warn", "Memory is almost full", more, "")
	} else if f.MemPct > 0 {
		add("memory", "ok", "Enough memory", fmt.Sprintf("%.0f%% in use", f.MemPct), "")
	}

	if w := f.Win; w != nil {
		if w.WU != nil && *w.WU >= 0 {
			switch d := *w.WU; {
			case d > 180:
				add("updates", "bad", "No Windows updates in "+daysText(d), "This PC is missing security fixes.", "wuscan")
			case d > 60:
				add("updates", "warn", "No Windows updates in "+daysText(d), "", "wuscan")
			default:
				add("updates", "ok", "Windows is up to date", "Last update "+daysText(d)+" ago", "")
			}
		}
		if w.Own > 0 && !w.Spared { // it runs right now, or nobody would be asking; the next update may be taken again
			add("spared", "warn", "Windows Defender has taken neiner//remote for malware here", "It may remove it at the next update. As administrator on that PC: Add-MpPreference -ExclusionPath \"$env:ProgramFiles\\NeinerRemote\"", "")
		}
		other := len(w.Av) > 0
		switch {
		case len(w.Threats) > 0:
			add("virus", "bad", "Windows found something harmful", strings.Join(w.Threats, ", ")+". A full scan is a good idea.", "avscan")
		case w.Mp != nil && w.Mp.On && !w.Mp.Rt && !other:
			add("virus", "bad", "Virus protection is turned off", "", "avon")
		case w.Mp != nil && !w.Mp.On && !other:
			add("virus", "bad", "No virus protection is running", "", "avon")
		case w.Mp != nil && w.Mp.On && w.Mp.Rt && w.Mp.Age > 7 && w.Mp.Age < 60000 && !other:
			add("virus", "warn", "Virus protection is out of date", "Its last update was "+daysText(float64(w.Mp.Age))+" ago.", "avupdate")
		case other:
			add("virus", "ok", "Protected by "+w.Av[0], "", "")
		case w.Mp != nil:
			add("virus", "ok", "Virus protection is on and current", "", "")
		}
		if len(w.Fw) > 0 {
			add("firewall", "warn", "The firewall is off", "For these networks: "+strings.Join(w.Fw, ", ")+".", "firewall")
		} else {
			add("firewall", "ok", "The firewall is on", "", "")
		}
		switch {
		case w.Bsod > 0:
			add("crash", "bad", "Windows crashed "+times(w.Bsod)+" in the last two weeks", "Usually a driver, bad memory or a failing drive.", "")
		case w.Power > 0:
			add("crash", "warn", "It shut off without warning "+times(w.Power)+" in the last two weeks", "Someone held the power button, the battery ran out, or the power went.", "")
		default:
			add("crash", "ok", "No crashes in the last two weeks", "", "")
		}
		if len(w.Apps) > 0 && w.Apps[0].C >= 3 && w.Apps[0].N != "" {
			add("apps", "warn", w.Apps[0].N+" keeps crashing", times(w.Apps[0].C)+" in the last week. Updating or reinstalling it usually helps.", "")
		}
	}

	if h := f.Hw; h != nil {
		sick, silent := false, 0
		for _, d := range h.Disks {
			if d.H == "" || d.H == "Unknown" {
				silent++
			}
			if d.H == "Warning" || d.H == "Unhealthy" {
				sick = true
				add("drive", "bad", "A drive is failing", d.N+" says so itself. Back up what's on this PC now.", "")
			}
		}
		if !sick && silent > 0 {
			if silent >= h.N {
				add("drive", "ok", "The drives don't say how they are", "Nothing points to a problem, but these drives don't report their health.", "")
			} else {
				add("drive", "ok", "The drives are healthy", plural(silent, "drive")+" of them won't say.", "")
			}
		} else if !sick && h.N > 0 {
			add("drive", "ok", "The drives are healthy", "", "")
		}
		if h.Bat != nil && *h.Bat > 0 {
			switch b := min(*h.Bat, 100); {
			case b < 50:
				add("battery", "warn", "The battery is worn out", fmt.Sprintf("It holds %.0f%% of what it did when it was new.", b), "")
			default:
				add("battery", "ok", "The battery is fine", fmt.Sprintf("Holds %.0f%% of what it did when it was new", b), "")
			}
		}
		if len(h.Dev) > 0 {
			add("device", "warn", "Something in this PC isn't working", strings.Join(h.Dev, ", ")+". It probably needs a driver.", "")
		}
	}

	if p := f.Prn; p != nil {
		name := ""
		if p.Prn != nil {
			name = p.Prn.N
		}
		real := name != "" && !paperless(name)
		switch {
		case p.Jobs > 0:
			add("printer", "warn", plural(p.Jobs, "print job")+" stuck", "Clearing them out usually gets the printer going again. Whatever is still waiting has to be printed again.", "spooler")
		case p.Down:
			add("printer", "warn", "Printing has stopped working", "The part of Windows that prints isn't running.", "spooler")
		case real && p.Prn.St >= 3 && p.Prn.St <= 8 && p.Prn.St != 5:
			add("printer", "warn", name+": "+[]string{"low on paper", "out of paper", "", "out of ink or toner", "a door is open", "paper jam"}[p.Prn.St-3], "", "")
		case real && (p.Prn.Off || p.Prn.St == 9):
			add("printer", "warn", "The printer is offline", name+". Check that it's on and on the same Wi-Fi.", "")
		case real:
			add("printer", "ok", "The printer is ready", name, "")
		}
	}

	if f.Skew != nil {
		s, dir := *f.Skew, "ahead"
		if s < 0 {
			s, dir = -s, "behind"
		}
		if s > 90 {
			by := plural(int(s/60+.5), "minute")
			if s > 5400 {
				by = plural(int(s/3600+.5), "hour")
			}
			if s > 2*86400 {
				by = daysText(s / 86400)
			}
			add("clock", "warn", "The clock is wrong", "It's "+by+" "+dir+". Websites and sign-ins can fail because of it.", "clock")
		} else {
			add("clock", "ok", "The clock is right", "", "")
		}
	}

	if f.NetTry > 0 {
		how := fmt.Sprintf("%.0f ms to the server", f.NetMs)
		if f.WiFi > 0 {
			how += fmt.Sprintf(", Wi-Fi signal %d%%", f.WiFi)
		}
		switch {
		case f.NetFail*4 >= f.NetTry:
			add("internet", "warn", "The internet connection drops out", fmt.Sprintf("%d of %d tries failed.", f.NetFail, f.NetTry), "")
		case f.WiFi > 0 && f.WiFi < 45:
			add("internet", "warn", "The Wi-Fi signal is weak", how+". Moving the PC or the router closer helps.", "")
		case f.NetMs > 250:
			add("internet", "warn", "The internet is slow to answer", how, "")
		default:
			add("internet", "ok", "The internet is good", how, "")
		}
	}

	var missed []string // said out loud, so silence never looks like good news
	for _, m := range []struct {
		gone bool
		what string
	}{{f.Win == nil, "updates, virus protection, crashes"}, {f.Hw == nil, "drive health"}, {f.Prn == nil, "printer"}} {
		if m.gone {
			missed = append(missed, m.what)
		}
	}
	if len(missed) > 0 {
		add("missed", "warn", "Some things couldn't be checked", "Windows didn't answer in time about: "+strings.Join(missed, ", ")+". Try again in a few minutes.", "")
	}

	rank := map[string]int{"bad": 0, "warn": 1, "ok": 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Level] < rank[out[j].Level] })
	return out
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	if n == 2 {
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

// paperless: printers that aren't one.
func paperless(n string) bool {
	n = strings.ToLower(n)
	for _, s := range []string{"pdf", "xps", "onenote", "fax", "remote desktop"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}
