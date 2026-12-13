package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
)

type Song struct{ Title, Source, URL string }

var stations = map[string]Song{
	"bollywood": {"Bollywood 2010s", "Radio", "https://drive.uber.radio/uber/bollywood2010s/icecast.audio"},
	"punjabi":   {"Radio Risham Punjabi", "Radio", "https://stream.zeno.fm/4pd041xv1a0uv"},
	"lofi":      {"Lo-fi Focus", "Radio", "https://stream.bigfm.de/lofifocus/mp3-128/radiobrowser"},
}
var trackIdPattern = regexp.MustCompile(`^[A-Za-z0-9]{22}$`)
var trackLibraryLock sync.Mutex

const trackLibrary = "spotify-tracks.json"

func spotifyTrackID(input string) string {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "spotify:track:") {
		id := strings.TrimPrefix(input, "spotify:track:")
		if trackIdPattern.MatchString(id) {
			return id
		}
		return ""
	}
	u, e := url.Parse(input)
	if e != nil || u.Scheme != "https" || u.Host != "open.spotify.com" || u.User != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) == 3 && strings.HasPrefix(parts[0], "intl-") {
		parts = parts[1:]
	}
	if len(parts) == 2 && parts[0] == "track" && trackIdPattern.MatchString(parts[1]) {
		return parts[1]
	}
	return ""
}

func songName(q string) string {
	q = strings.ToLower(strings.Join(strings.Fields(q), " "))
	q = strings.ReplaceAll(q, " by ", " ")
	return strings.Trim(strings.TrimSpace(q), ".?!")
}
func readTrackLibrary() (map[string]string, error) {
	library := make(map[string]string)
	b, err := os.ReadFile(trackLibrary)
	if os.IsNotExist(err) {
		return library, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &library); err != nil {
		return nil, err
	}
	if library == nil {
		library = make(map[string]string)
	}
	return library, nil
}
func rememberTrack(name, link string) error {
	name = songName(name)
	id := spotifyTrackID(link)
	if name == "" || len(name) > 160 || strings.Contains(name, "://") || id == "" {
		return fmt.Errorf("Enter a song name and a Spotify track link.")
	}
	trackLibraryLock.Lock()
	defer trackLibraryLock.Unlock()
	library, err := readTrackLibrary()
	if err != nil {
		return fmt.Errorf("Couldn't read your saved Spotify tracks.")
	}
	if len(library) >= 250 && library[name] == "" {
		return fmt.Errorf("Your track list is full.")
	}
	library[name] = id
	b, err := json.Marshal(library)
	if err != nil {
		return err
	}
	if err = os.WriteFile(trackLibrary+".tmp", b, 0600); err != nil {
		return err
	}
	return os.Rename(trackLibrary+".tmp", trackLibrary)
}

func exact(q string, v Song) bool { return v.Source == "Radio" || v.Source == "Spotify TV" }
func findMusic(q string) []Song {
	if id := spotifyTrackID(q); id != "" {
		return []Song{{"Spotify track", "Spotify TV", "spotify:track:" + id}}
	}
	request := strings.Trim(strings.TrimSpace(strings.ToLower(q)), ".?!")
	q = songName(q)
	if q == "" || len(q) > 160 {
		return nil
	}
	trackLibraryLock.Lock()
	library, _ := readTrackLibrary()
	id := library[q]
	trackLibraryLock.Unlock()
	if trackIdPattern.MatchString(id) {
		return []Song{{q, "Spotify TV", "spotify:track:" + id}}
	}
	switch q {
	case "music", "hindi", "hindi music", "bollywood music", "hindi songs", "bollywood songs", "hindi radio", "bollywood radio":
		q = "bollywood"
	case "punjabi music", "punjabi songs", "punjabi radio":
		q = "punjabi"
	case "lo-fi", "lo fi", "lofi music", "lo-fi music", "lo fi music":
		q = "lofi"
	}
	if s, ok := stations[q]; ok {
		return []Song{s}
	}
	return []Song{{q, "Spotify TV", "spotify:search:" + url.PathEscape(request)}}
}
