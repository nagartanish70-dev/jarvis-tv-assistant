package main

import "testing"

func TestPlaybackVoice(t *testing.T) {
	cases := map[string]string{
		"stop playing":              "stop",
		"stop playing the music":    "stop",
		"STOP THE VIDEO":            "stop",
		"pause the song on Spotify": "pause",
		"pause it":                  "pause",
		"resume music":              "play",
		"keep playing":              "play",
		"continue playing the song": "play",
		"play the next song":        "next",
		"skip to the next track":    "next",
		"play the previous song":    "previous",
		"Play Despacito":            "",
		"play music":                "",
		"play stop playing":         "",
		"how do I stop playing":     "",
	}
	for phrase, want := range cases {
		if got := playbackVoice(phrase); got != want {
			t.Errorf("%q mapped to %q, want %q", phrase, got, want)
		}
	}
}
