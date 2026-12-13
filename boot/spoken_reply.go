package main

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
)

type voiceReply struct {
	http.ResponseWriter
	spoken strings.Builder
	quiet  bool
	hindi  bool
}

// Android handles speech before starting media, so the HTTP reply stays text-only.
func quietPlaybackReply(w http.ResponseWriter) {
	if reply, ok := w.(*voiceReply); ok {
		reply.quiet = true
	}
}

func (r *voiceReply) Write(data []byte) (int, error) {
	n, err := r.ResponseWriter.Write(data)
	if n > 0 && r.spoken.Len()+n <= 3500 {
		r.spoken.Write(data[:n])
	}
	return n, err
}

func (r *voiceReply) speak() {
	if r.quiet {
		return
	}
	text := strings.TrimSpace(r.spoken.String())
	if i := strings.LastIndex(text, " (Wikipedia, "); i >= 0 {
		text = text[:i]
	}
	if i := strings.LastIndex(text, " (Simple English Wikipedia, "); i >= 0 {
		text = text[:i]
	}
	if i := strings.LastIndex(text, " (Source, "); i >= 0 {
		text = text[:i]
	}
	if text == "" {
		return
	}
	if _, err := strconv.ParseFloat(text, 64); err == nil {
		text = "The answer is " + text + "."
	}
	text = strings.Replace(text, " HTTP ", " ", 1)
	for _, item := range [][2]string{
		{"Stop sent.", "Stopped."},
		{"Pause sent.", "Paused."},
		{"Resume sent.", "Resuming."},
		{"Next track sent.", "Skipping to the next track."},
		{"Previous track sent.", "Going back to the previous track."},
	} {
		if text == item[0] {
			text = item[1]
			break
		}
	}
	if r.hindi {
		text = hindiResponse(text)
	}
	payload := base64.RawStdEncoding.EncodeToString([]byte(text))
	_ = act("say:" + payload)
}
