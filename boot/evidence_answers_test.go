package main

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestEvidenceQuestions(t *testing.T) {
	for _, tc := range []struct{ utterance, kind, search string }{
		{"how many bones are there in the human body", "count", "bones human body"},
		{"human body bones count", "count", "bones human body"},
		{"how many sides does a hexagon have", "count", "sides hexagon"},
		{"how far is the Moon from Earth", "measure", "moon earth distance"},
		{"Mount Everest height", "measure", "mount everest height"},
		{"who discovered penicillin", "discovery", "penicillin"},
		{"when did Titanic sink", "date", "Titanic sink"},
	} {
		got, ok := parseEvidence(prepareVoice(tc.utterance).Command)
		if !ok || got.kind != tc.kind || got.search != tc.search {
			t.Errorf("%q: got %+v", tc.utterance, got)
		}
	}
}

func TestEvidenceRequiresRequestedFact(t *testing.T) {
	const page = `<div>
		<p>The skeleton protects the body and supports muscles.</p>
		<p>A human adult skeleton usually contains 206 bones.</p>
		<p>A human infant has around 270 bones.</p>
		<p>The adult skull alone contains 22 bones.</p>
	</div>`
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ question, expected string }{
		{"how many bones in the human body", "206 bones"},
		{"how many bones does a human infant have", "270 bones"},
		{"how many teeth are in the human body", ""},
	} {
		q, _ := parseEvidence(tc.question)
		reply := selectEvidence(root, "Human skeleton", q).text
		if (tc.expected == "" && reply != "") || !strings.Contains(reply, tc.expected) {
			t.Errorf("%q: got %q", tc.question, reply)
		}
	}
}

func TestParaphrasedFacts(t *testing.T) {
	for _, test := range []struct{ input, kind, unit string }{
		{"what's the total number of bones an adult has", "count", "bones"},
		{"a grown-up has how many bones", "count", "bones"},
		{"in the human body how many bones", "count", "bones"},
		{"what's the bone count for a person", "count", "bone"},
		{"how many permanent teeth do people have", "count", "permanent teeth"},
		{"penicillin was discovered by whom", "discovery", ""},
		{"who was the scientist who found penicillin", "discovery", ""},
		{"Titanic sank what year", "date", "sank"},
		{"what year did the Titanic go down", "date", "sink"},
		{"what's water made of", "composition", ""},
		{"what is a compass used for", "purpose", ""},
		{"at what temperature does water freeze", "phase", "freezing"},
		{"boiling point of water", "phase", "boiling"},
	} {
		text := normalizeFactQuestion(prepareVoice(test.input).Command)
		q, ok := parseEvidence(text)
		if !ok || q.kind != test.kind || q.unit != test.unit {
			t.Errorf("%q normalized to %q, parsed %+v", test.input, text, q)
		}
	}
	for _, text := range []string{"difference between weather and climate", "weather vs climate", "how is weather different from climate"} {
		a, b, ok := compareTopics(normalizeFactQuestion(text))
		if !ok || a != "weather" || b != "climate" {
			t.Errorf("comparison %q yielded %q and %q", text, a, b)
		}
		if _, weather := weatherLocation(text); weather {
			t.Errorf("comparison was routed to a weather lookup: %q", text)
		}
	}
	for _, test := range []struct{ input, kind, topic string }{
		{"where exactly is the Taj Mahal located", "location", "Taj Mahal"},
		{"what does photosynthesis mean in simple words", "summary", "photosynthesis"},
		{"what causes a rainbow", "reason", "a rainbow"},
	} {
		text := normalizeFactQuestion(prepareVoice(test.input).Command)
		got := parseFact(text)
		if got.Kind != test.kind || got.Topic != test.topic {
			t.Errorf("%q normalized to %q, parsed %+v", test.input, text, got)
		}
	}
}

func TestCompositionRejectsExcludedIngredient(t *testing.T) {
	root, err := html.Parse(strings.NewReader(`<p>Dry matter consists of all constituents excluding water.</p>
		<p>Water flows through a cycle consisting of the following steps:</p>
		<figure><figcaption>A water molecule consists of two hydrogen atoms and one oxygen atom.</figcaption></figure>`))
	if err != nil {
		t.Fatal(err)
	}
	q, _ := parseEvidence(normalizeFactQuestion("What's water made of?"))
	reply := selectEvidence(root, "Water", q).text
	if !strings.Contains(reply, "hydrogen atoms") {
		t.Errorf("composition: %q", reply)
	}
}

func TestChronologyRequiresTheRequestedEvent(t *testing.T) {
	root, err := html.Parse(strings.NewReader(`<article>
	<table class="infobox"><tr><td>Illustration from the 1902–1907 expedition.
	<table><tr><th>Date</th><td>15 June 1902 – 4 July 1907</td></tr></table></td></tr></table>
	<p>The Coastal Expedition started on 2 March 1901.</p>
	<p>The Northern Expedition began on 15 June 1902, departing from its main port.</p>
	</article>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ question, expected string }{
		{"when did the Northern Expedition started", "Northern Expedition began on June 15, 1902."},
		{"when did the Northern Expedition end", "Northern Expedition ended on July 4, 1907."},
		{"when did the Northern Expedition launch", ""},
	} {
		q, ok := parseEvidence(test.question)
		if !ok || chronology(root, "Northern Expedition", q, true) != test.expected {
			t.Errorf("%q got %q, want %q", test.question, chronology(root, "Northern Expedition", q, true), test.expected)
		}
	}
	q, _ := parseEvidence("when did the Northern Expedition start")
	wrong, _ := html.Parse(strings.NewReader(`<p>The Coastal Expedition began on 2 March 1901.</p>`))
	if got := chronology(wrong, "Northern Expedition", q, true); got != "" {
		t.Fatalf("unrelated event was accepted: %q", got)
	}
}
