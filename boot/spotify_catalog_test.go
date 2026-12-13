package main

import (
	"testing"
)

func TestCatalogMatching(t *testing.T) {
	for _, tc := range []struct {
		request, title, artist string
		match                  bool
	}{
		{"skylight by river quartet", "Skylight (Over Water) [with Guests]", "River Quartet", true},
		{"sky light by riverquartet", "Skylight (Over Water)", "River Quartet", true},
		{"skylight over", "Skylight (Over Water)", "River Quartet", true},
		{"skylight by wrong band", "Skylight (Over Water)", "River Quartet", false},
		{"skylight by river quartet", "Skylight (Part 2)", "River Quartet", false},
		{"skylight by river quartet", "Skylight [Instrumental]", "River Quartet", false},
		{"skylight by river quartet", "Skylight (Over Water) [Remix]", "River Quartet", false},
		{"champion will rise", "Champions Will Rise", "Test Artist", true},
		{"slow moon rize by the quartet", "Slow Moon Rise", "The Quartet", true},
		{"sky full of stars coldplay", "A Sky Full of Stars", "Coldplay", true},
		{"the ivory birds by river quartet", "The Ivory Birds", "River Quartet", true},
		{"the ivory birds by river quartet", "The Ivory Birds", "Another Artist", false},
		{"the ivory birds", "The Ivory Birds - Sped Up", "River Quartet", false},
		{"the ivory birds sped up", "The Ivory Birds - Sped Up", "River Quartet", true},
		{"the ivory birds", "The Ivory Birds Part 2", "River Quartet", false},
		{"moon", "mood", "Test Artist", false},
	} {
		if match := trackSearchFit(tc.request, musicCredit{Title: tc.title, Artist: tc.artist}) > 0; match != tc.match {
			t.Errorf("%q vs %q by %q: matched=%v", tc.request, tc.title, tc.artist, match)
		}
	}
}

func TestRecoverArtist(t *testing.T) {
	track := musicCredit{Title: "Painted Glass", Artist: "Morgan Riley & Someone Else"}
	for _, tc := range []struct {
		q    string
		want bool
	}{
		{"painted glass by morgan rily", true},
		{"painted glass by morgon riley", true},
		{"painted glass by totally different", false},
		{"another song by morgan rily", false},
		{"painted glass by morgan", false},
		{"painted glass", false},
	} {
		corrected, list := recoverArtist(tc.q, []musicCredit{track})
		if (len(list) > 0) != tc.want || tc.want && trackSearchFit(corrected, track) == 0 {
			t.Errorf("%q -> %q", tc.q, corrected)
		}
	}
	_, ambiguous := recoverArtist("painted glass by morgan rily", []musicCredit{track, {Title: "Painted Glass", Artist: "Morgan Rilly"}})
	if len(ambiguous) != 0 {
		t.Error("ambiguous credit")
	}
}
func TestOpenTitleMatch(t *testing.T) {
	for _, pair := range [][2]string{{"after glow", "Afterglow"}, {"firefliez", "Fireflies"}, {"the painted jars", "Painted Jars"}} {
		if titleFit(pair[0], pair[1]) == 0 {
			t.Errorf("expected live candidate %v", pair)
		}
	}
	for _, pair := range [][2]string{{"blue", "blur"}, {"loud", "love"}, {"the garden", "the garden part two"}} {
		if titleFit(pair[0], pair[1]) != 0 {
			t.Errorf("incorrect candidate %v", pair)
		}
	}
}
func TestVowelSpelling(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		ok   bool
	}{
		{"kaalaa chaashmaa", "kala chashma", true},
		{"dil ki dhun", "dil ki dhoon", true},
		{"deevaanee mastaanee", "diwani mastani", true},
		{"naa jaane", "na jaane remix", false},
		{"naa jaane", "na maane", false},
		{"fool", "ful", false},
	} {
		if sameVowels(tt.a, tt.b) != tt.ok {
			t.Errorf("%q %q", tt.a, tt.b)
		}
	}
	if trackSearchFit("kaalaa chaashmaa by some artist", musicCredit{Title: "Kala Chashma", Artist: "Another Artist"}) != 0 {
		t.Fatal("ignored artist")
	}
}
func TestBoundaryRecovery(t *testing.T) {
	for _, pair := range [][2]string{{"saavan mulay", "savan mule"}, {"safarand il", "safar an dil"}, {"aankhon mein", "ankhon mein"}} {
		if !shiftedTitle(pair[0], pair[1]) {
			t.Errorf("did not recover %v", pair)
		}
	}
	for _, pair := range [][2]string{{"blue sky", "blue sea"}, {"night falling", "night calling"}, {"hello hello", "hello"}, {"dark night", "dark night live"}, {"no way", "no we"}} {
		if shiftedTitle(pair[0], pair[1]) {
			t.Errorf("incorrect match %v", pair)
		}
	}
	if trackSearchFit("saavan mulay by someone", musicCredit{Title: "Savan Mule", Artist: "another performer"}) != 0 {
		t.Fatal("ignored artist constraint")
	}
}

func TestArtistRecoveryWithSubtitle(t *testing.T) {
	raw := "painted glass by morgan rily"
	candidates := []musicCredit{{Title: "Painted Glass (Blue Sky) [Instrumental]", Artist: "Morgan Riley"}, {Title: "Painted Glass (Blue Sky)", Artist: "Morgan Riley"}}
	corrected, list := recoverArtist(raw, candidates)
	if len(list) != 1 || corrected != "painted glass by morgan riley" || trackSearchFit(corrected, list[0]) == 0 {
		t.Fatal(corrected, list)
	}
}

func TestCorroboratedCredit(t *testing.T) {
	tracks := []musicCredit{{Title: "Skylight (Over Water)", Artist: "River Stone"}, {Title: "Skylight [Instrumental]", Artist: "River Stone"}}
	q, found := corroboratedArtist("skylight", "river", "tn", tracks)
	if q != "skylight by river stone" || len(found) != 1 {
		t.Fatal(q, found)
	}
	if _, found := corroboratedArtist("skylight", "river", "bk", tracks); len(found) != 0 {
		t.Fatal(found)
	}
	if _, found := corroboratedArtist("skylight", "river", "tn", append(tracks, musicCredit{Title: "Skylight", Artist: "River Tone"})); len(found) != 0 {
		t.Fatal(found)
	}
}

func TestBilingualCreditAlignment(t *testing.T) {
	first, tail := bilingualCredit("velvet by liver sound", "वेलवेट रिवर टोन")
	if first != "rivar" || tail != "tn" {
		t.Fatal(first, tail)
	}
	if f, _ := bilingualCredit("different by liver sound", "वेलवेट रिवर टोन"); f != "" {
		t.Fatal("conflicting titles")
	}
}

func TestVoiceCreditChecks(t *testing.T) {
	group := map[string][]musicCredit{"skylight": {{Title: "Skylight", Artist: "Blue Wester"}, {Title: "Skylight [Instrumental]", Artist: "Blue Wester"}}}
	q, list := spokenCreditMatch("blue bester", group)
	if q != "skylight by blue wester" || len(list) != 1 {
		t.Fatal(q, list)
	}
	for _, wrong := range []string{"red bester", "blue dancer", "bester"} {
		if _, list := spokenCreditMatch(wrong, group); len(list) > 0 {
			t.Fatal(wrong, list)
		}
	}
	group["skylight"] = append(group["skylight"], musicCredit{Title: "Skylight", Artist: "Blue Bister"})
	if _, list := spokenCreditMatch("blue bester", group); len(list) > 0 {
		t.Fatal("ambiguous")
	}
	if len(joinedSpellings("sun flower")) == 0 || len(joinedSpellings("ice tea")) != 0 {
		t.Fatal("dictionary bounds")
	}
}
