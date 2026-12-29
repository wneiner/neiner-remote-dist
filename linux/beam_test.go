package main

import "testing"

func TestBeam(t *testing.T) {
	draw := func(rows ...string) ([]byte, int, int) {
		w, h := 32, 32
		p := make([]byte, w*h*4)
		for y, r := range rows {
			for x, c := range r {
				if c != '.' {
					p[(y*w+x)*4+3] = 255
				}
			}
		}
		return p, w, h
	}
	mid := func(n int, a string) (o []string) {
		for range n {
			o = append(o, a)
		}
		return
	}
	beam := append(append([]string{"###.###", "...#..."}, mid(14, "...#...")...), "...#...", "###.###")
	if p, w, h := draw(beam...); !isBeam(p, w, h, 3, 9) {
		t.Error("the text pointer isn't recognized")
	}
	arrows := []string{"....#....", "...###...", "..#####..", ".#######.", "#########"}
	tall := append(append(append([]string{}, arrows...), mid(10, "....#....")...), "#########", ".#######.", "..#####..", "...###...", "....#....")
	if p, w, h := draw(tall...); isBeam(p, w, h, 4, 10) {
		t.Error("the arrows for making something taller aren't for text")
	}
	arrow := []string{"#", "##", "###", "####", "#####", "######", "#######", "########", "#########", "######", "##.##", "#..##", "....##", "....##"}
	if p, w, h := draw(arrow...); isBeam(p, w, h, 0, 0) {
		t.Error("the arrow isn't for text")
	}
}
