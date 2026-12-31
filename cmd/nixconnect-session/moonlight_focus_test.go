package main

import "testing"

func TestWindowIDFromXdotool(t *testing.T) {
	id, ok := windowIDFromXdotool("56623153\n")
	if !ok || id != "56623153" {
		t.Fatalf("unexpected parse %q %v", id, ok)
	}
	if _, ok := windowIDFromXdotool("not-a-window\n"); ok {
		t.Fatal("invalid window accepted")
	}
}

func TestParseXpropValue(t *testing.T) {
	value, ok := parseXpropValue("GAMESCOPECTRL_BASELAYER_WINDOW(CARDINAL) = 56623153\n")
	if !ok || value != "56623153" {
		t.Fatalf("unexpected parse %q %v", value, ok)
	}
	if _, ok := parseXpropValue("GAMESCOPE_FOCUSED_WINDOW:  not found.\n"); ok {
		t.Fatal("missing property accepted")
	}
	if _, ok := parseXpropValue("no such atom 'X'.\n"); ok {
		t.Fatal("missing atom accepted")
	}
}
