package main

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestSpokenMathRecognitionArtifacts(t *testing.T) {
	for _, phrase := range []string{"s two plus two", "what's nine minus for"} {
		value, ok := calculate(phrase)
		want := 4.0
		if strings.Contains(phrase, "nine") {
			want = 5
		}
		if !ok || value != want {
			t.Errorf("calculate(%q) = %v, %v", phrase, value, ok)
		}
	}
	if _, ok := calculate("what for"); ok {
		t.Fatal("ordinary speech was accepted as math")
	}
}

func TestVoicePhrasing(t *testing.T) {
	cases := []struct{ input, want string }{
		{"Hey Jarvish, could you please put on Swimming Pool by Marie Madeleine on Spotify?", "play Swimming Pool by Marie Madeleine on spotify"},
		{"Please watch Behind the Scenes", "play Behind the Scenes on youtube"},
		{"Can you search YouTube for moon landing?", "play moon landing on youtube"},
		{"Find on Spotify The Kill 2", "play The Kill 2 on spotify"},
		{"I want to hear All the Stars using Spotify", "play All the Stars on spotify"},
		{"Play me rock with You", "play rock with You"},
		{"launch the TV settings", "settings"},
		{"Could you turn it down?", "quieter"},
		{"Please pause Spotify!", "pause"},
		{"Wake up the TV", "wake"},
		{"tell me who is the president of France", "who is the president of France"},
		{"prime minister of India right now", "Who is the prime minister of India right now"},
		{"the capital of Japan", "What is the capital of Japan"},
		{"what is a good tutorial on YouTube?", "what is a good tutorial on YouTube?"},
		{"Play https://youtu.be/M7lc1UVf-VE", "Play https://youtu.be/M7lc1UVf-VE"},
		{"What is nine plus two?", "What is nine plus two?"},
	}
	for _, tc := range cases {
		if got := prepareVoice(tc.input); got.Command != tc.want || got.Clarification != "" {
			t.Errorf("%q: got %+v; want %q", tc.input, got, tc.want)
		}
	}
	for _, input := range []string{"play a song", "open spotify then pause", "help"} {
		if got := prepareVoice(input); got.Command != "" || got.Clarification == "" {
			t.Errorf("expected clarification or help for %q: %+v", input, got)
		}
	}
	if !strings.Contains(askForMore("connect my spotify"), "song title") {
		t.Fatal("expected Spotify-specific clarification")
	}
	if q := parseFact("Who is the President of USA right now?"); q.Kind != "incumbent" || q.Topic != "president of the United States" {
		t.Errorf("office alias %+v", q)
	}
}

func TestWeatherPhrasing(t *testing.T) {
	for _, tc := range []struct{ input, place string }{
		{"Get Weather Updates", ""},
		{"Delhi weather", "Delhi"},
		{"what's the weather like in New Delhi today?", "New Delhi"},
		{"could you tell me the weather in Paris, Texas?", "Paris, Texas"},
		{"temperature in Bengaluru right now", "Bengaluru"},
		{"how hot is it in Paris Texas", "Paris Texas"},
		{"Tokyo Japan current temperature", "Tokyo Japan"},
		{"weather near me", ""},
	} {
		if place, ok := weatherLocation(prepareVoice(tc.input).Command); !ok || place != tc.place {
			t.Errorf("%q: place=%q, weather=%v", tc.input, place, ok)
		}
	}
	for _, phrase := range []string{"play Stormy Weather", "what is space weather?", "play weather forecast on YouTube"} {
		if _, ok := weatherLocation(prepareVoice(phrase).Command); ok {
			t.Errorf("unexpected weather lookup for %q", phrase)
		}
	}
}

func TestFirstOfficeHolder(t *testing.T) {
	for _, input := range []string{"Who was India's 1st prime minister?", "first prime minister of India", "Who served as the first prime minister of India?"} {
		query := parseFact(normalizeFactQuestion(input))
		if query.Topic != "prime minister of India" || query.Kind != "first office" {
			t.Errorf("%q: %+v", input, query)
		}
	}
	root, err := html.Parse(strings.NewReader(`<table class="infobox"><tr><td>Incumbent <a title="Present Official" href="/wiki/Present_Official">Present Official</a></td></tr><tr><th>First&nbsp;holder</th><td><a title="Original Official" href="/wiki/Original_Official">Original Official</a></td></tr></table>`))
	if err != nil {
		t.Fatal(err)
	}
	query := parseFact(normalizeFactQuestion("Example's first president"))
	if answer := readFact(root, query, "President of Example"); answer != "Original Official was the first president of Example." {
		t.Errorf("first holder: %q", answer)
	}
}

func TestGeneralQuestionFragments(t *testing.T) {
	for _, tc := range []struct{ input, topic, kind string }{
		{"Uh, India prime minister right now", "prime minister of India", "incumbent"},
		{"who the president US", "president of the United States", "incumbent"},
		{"tell me Japan's capital", "Japan", "capital"},
		{"what currency South Korea", "South Korea", "currency"},
		{"what what is, um, the capital of Spain", "Spain", "capital"},
		{"Apple Inc. CEO", "Apple Inc.", "ceo"},
		{"Albert Einstein born when", "Albert Einstein", "born"},
		{"where Albert Einstein born", "Albert Einstein", "birthplace"},
		{"how does photosynthesis work", "photosynthesis", "summary"},
		{"um what gravity", "gravity", "summary"},
		{"meaning of entropy", "entropy", "summary"},
		{"carbon dioxide chemical formula", "carbon dioxide", "chemical formula"},
		{"director of Spirited Away", "Spirited Away", "director"},
		{"who directed Spirited Away", "Spirited Away", "director"},
		{"wrote Pride and Prejudice", "Pride and Prejudice", "author"},
		{"carbon dioxide formula", "carbon dioxide", "chemical formula"},
	} {
		command := prepareVoice(tc.input).Command
		if q := parseFact(command); q.Topic != tc.topic || q.Kind != tc.kind {
			t.Errorf("%q: got %+v, want %s / %s", tc.input, q, tc.topic, tc.kind)
		}
	}
	hit := pageHit{Title: "Photosynthesis", Redirect: "Photosyntesis"}
	if !hit.matches("photosyntesis") || hit.matches("photosynthesis myth") {
		t.Fatal("expected a verified redirect, not a partial title match")
	}
	root, err := html.Parse(strings.NewReader(`<table class="infobox"><tr><td><a>Chemical formula</a></td><td>CO<sub>2</sub></td></tr></table>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := readFact(root, parseFact("carbon dioxide chemical formula"), "Carbon dioxide"); got != "The chemical formula of Carbon dioxide is CO2." {
		t.Errorf("chemical formula: %q", got)
	}
	if got := shortAnswer("Gravity (from Latin) draws objects together."); got != "Gravity draws objects together." {
		t.Errorf("short answer: %q", got)
	}
	if got := shortAnswer("Plants convert light energy—from sunlight—into chemical energy."); got != "Plants convert light energy into chemical energy." {
		t.Errorf("short answer spacing: %q", got)
	}
	reason, err := html.Parse(strings.NewReader(`<p>The sky looks blue because air molecules scatter shorter wavelengths of sunlight more strongly.</p>`))
	if err != nil {
		t.Fatal(err)
	}
	if result := relevantReason(reason, "sky blue"); !strings.Contains(result, "scatter shorter wavelengths") {
		t.Errorf("reason extraction: %q", result)
	}
}

func TestOpenMusicRequests(t *testing.T) {
	for _, title := range []string{"despot", "the space at all", "all the starts", "believeer", "despacito", "the kill two", "all the stars", "believer", "a new unheard title by a new artist"} {
		got := prepareVoice("play " + title)
		if got.Command != "play "+title {
			t.Errorf("rewritten %q: %+v", title, got)
		}
		songs := findMusic(title)
		if len(songs) != 1 || !strings.HasPrefix(songs[0].URL, "spotify:search:") {
			t.Errorf("not a live search: %q", title)
		}
	}
}

func TestMicCheckAction(t *testing.T) {
	if !gate.TryLock() {
		t.Fatal("unexpected busy bridge")
	}
	defer gate.Unlock()
	if err := act("mic-check"); err == nil || err.Error() != "busy" {
		t.Fatalf("mic check did not reach the bridge: %v", err)
	}
	if err := act("mic-check-extra"); err == nil || err.Error() != "unknown" {
		t.Fatalf("unexpected command accepted: %v", err)
	}
}

func TestMicTruncatedRepeat(t *testing.T) {
	for _, title := range []string{"midnight sun", "jackpot", "very very good", "paper planes"} {
		base := "play " + title
		for _, suffix := range []string{"", " " + base, " " + base + " " + base + " " + base[:len(base)-2]} {
			if got := prepareVoice(base + suffix).Command; got != base {
				t.Errorf("%q -> %q", base+suffix, got)
			}
		}
	}
}

func TestHindiIntent(t *testing.T) {
	for in, want := range map[string]string{"पाँच मिनट का टाइमर लगाओ": "set timer for 5 minutes", "आज दिल्ली का मौसम कैसा है": "weather दिल्ली", "अगला गाना चलाओ": "next", "सात और नौ कितने हैं": "7 + 9", "आवाज़ कम करो": "volume down", "मुझे बारिश का गाना चलाओ": "play बारिश", "गाना बंद करो": "stop"} {
		if got := hindiIntent(in); got != want {
			t.Errorf("%q => %q", in, got)
		}
	}
}
