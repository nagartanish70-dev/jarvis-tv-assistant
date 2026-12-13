package main

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestOpenPassageRequiresSubjectAndPrefersMechanism(t *testing.T) {
	root, err := html.Parse(strings.NewReader(`<article>
	<p>Heated air can expand quickly because its molecules move faster at higher temperatures.</p>
	<p>Steel rails become longer as they heat up. This is caused by thermal expansion as atoms vibrate more strongly at higher temperatures.</p>
	</article>`))
	if err != nil {
		t.Fatal(err)
	}
	terms := openQuestionTerms("steel rails get longer in heat")
	got := scoreOpenPassage(root, "Thermal expansion", terms, nil, true)
	if !strings.Contains(got.text, "atoms vibrate") || strings.Contains(got.text, "Heated air") {
		t.Fatalf("wrong passage: %q", got.text)
	}
	got = scoreOpenPassage(root, "Thermal expansion", openQuestionTerms("stone pillars expand in hot weather"), nil, true)
	if got.text != "" {
		t.Fatalf("unrelated evidence accepted: %q", got.text)
	}
	got = scoreOpenPassage(root, "Thermal expansion", terms, []string{"aluminium"}, true)
	if got.text != "" {
		t.Fatalf("comparison missing a required subject was accepted: %q", got.text)
	}
}

func TestOpenComparisonNeedsBothSides(t *testing.T) {
	terms := openQuestionTerms("copper aluminum")
	if openContrastGrounded("Copper and aluminum can be compared with gold in conductivity.", terms) {
		t.Fatal("a comparison against a third material answered the question")
	}
	if !openContrastGrounded("Copper conducts electricity better than aluminum.", terms) {
		t.Fatal("a direct comparison was rejected")
	}
}

func TestOpenTopicRejectsUnrequestedMedia(t *testing.T) {
	if openTitleAllowed("Lobster emoji", "How many legs does a lobster have?") {
		t.Fatal("emoji counts are irrelevant to animal anatomy")
	}
	if !openTitleAllowed("Lobster emoji", "When was the lobster emoji approved?") {
		t.Fatal("an explicitly requested topic was rejected")
	}
}
