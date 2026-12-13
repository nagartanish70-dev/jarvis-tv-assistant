package main

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestEditorialRecommendations(t *testing.T) {
	for _, test := range []struct {
		text, topic string
		count       int
	}{
		{"recommend me top 3 perfume for daily use", "perfume for daily use", 3},
		{"suggest two board games for beginners", "board games for beginners", 2},
		{"best indoor plants for a shady apartment", "indoor plants for a shady apartment", 3},
		{"who was the first prime minister", "", 0},
	} {
		query, ok := parseRecommendation(test.text)
		if ok != (test.count != 0) || query.topic != test.topic || query.count != test.count {
			t.Errorf("%q: got %+v", test.text, query)
		}
	}
	q, _ := parseRecommendation("top 3 travel bags")
	root, err := html.Parse(strings.NewReader(`<main><h2>Features at a Glance</h2>
		<h2>How we test</h2><h2>1. Granite Daypack</h2><h2>2. Atlas Carry-on</h2>
		<h2>3. Ridge Travel Bag</h2></main>`))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(collectPicks(root, editorialHit{title: "Best travel bags"}, q), ", ")
	if got != "Granite Daypack, Atlas Carry-on, Ridge Travel Bag" {
		t.Errorf("unexpected recommendations: %q", got)
	}
}
