package clients

import "testing"

func TestJobFolder(t *testing.T) {
	for _, c := range []struct{ p, name, want string }{
		{"/dl/films/Dune", "Dune", "/dl/films/Dune"},
		{"/dl/films/Dune/sub/film.mkv", "Dune", "/dl/films/Dune"},
		{"/dl/films/Dune.2/film.mkv", "Dune", "/dl/films/Dune.2"},
		{"/dl/films/Dune.part/film.mkv", "Dune", ""},
		{"/dl/Dune/Dune/film.mkv", "Dune", "/dl/Dune/Dune"},
		{`C:\dl\Dune\film.mkv`, "Dune", `C:\dl\Dune`},
		{"/dl/films", "Dune", ""},
		{"/dl/films", "", ""},
	} {
		if got := JobFolder(c.p, c.name); got != c.want {
			t.Errorf("%s in %s: %q, want %q", c.name, c.p, got, c.want)
		}
	}
}

func TestParseNZB(t *testing.T) {
	n, err := ParseNZB([]byte(`<?xml version="1.0" encoding="iso-8859-1" ?><!DOCTYPE nzb PUBLIC "x" "y"><nzb><head><meta type="password">p</meta><meta type="name"> Dune </meta></head><file><segments><segment bytes="10">a</segment><segment bytes="-5">b</segment></segments></file></nzb>`))
	if err != nil || n.Name != "Dune" || n.Size != 10 {
		t.Errorf("%+v %v", n, err)
	}
	for _, bad := range []string{"", "text", "<html><segment/></html>", "<nzb></nzb>", "<nzb><file>"} {
		if _, err := ParseNZB([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
