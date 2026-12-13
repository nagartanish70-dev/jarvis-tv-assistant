package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"

	"github.com/brutella/hap"
	"github.com/brutella/hap/accessory"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"

	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var keys = map[string]string{"wake": "224", "sleep": "223", "home": "3", "back": "4", "louder": "24", "quieter": "25", "mute": "164", "play": "126", "pause": "127", "next": "87", "previous": "88", "up": "19", "down": "20", "left": "21", "right": "22", "select": "23", "settings": "176"}
var gate sync.Mutex
var sequence uint64

func text(name string) string {
	v, e := os.ReadFile(name)
	if e != nil {
		log.Fatal(e)
	}
	return strings.TrimSpace(string(v))
}
func info(n, id string) accessory.Info {
	return accessory.Info{Name: n, Manufacturer: "Local", Model: "MiTV4I", SerialNumber: "MiTV-" + id, Firmware: "1.0"}
}
func home(ip string) {
	bridge := accessory.NewBridge(info("Mi TV Bridge", "Bridge"))
	var list []*accessory.A
	for _, pair := range [][2]string{{"TV Wake", "wake"}, {"TV Sleep", "sleep"}, {"TV YouTube", "youtube"}, {"TV Home", "home"}, {"TV Louder", "louder"}, {"TV Quieter", "quieter"}, {"TV Mute", "mute"}, {"TV Pause", "pause"}, {"TV Play", "play"}, {"TV Back", "back"}} {
		sw := accessory.NewSwitch(info(pair[0], pair[1]))
		cmd := pair[1]
		sw.Switch.On.OnValueRemoteUpdate(func(v bool) {
			if v {
				go func() {
					if err := act(cmd); err != nil {
						log.Println("action:", err)
					}
					time.Sleep(400 * time.Millisecond)
					sw.Switch.On.SetValue(false)
				}()
			}
		})
		list = append(list, sw.A)
	}
	srv, e := hap.NewServer(hap.NewFsStore("pairings"), bridge.A, list...)
	if e != nil {
		log.Print(e)
		return
	}
	srv.Pin = text("pin")
	srv.SetupId = text("setup")
	srv.Ifaces = []string{"wlan0"}
	srv.Addr = ip + ":51826"
	log.Print("home bridge starting")
	log.Print(srv.ListenAndServe(context.Background()))
}
func main() {
	ip := ""
	iface, err := net.InterfaceByName("wlan0")
	if err != nil {
		log.Fatal(err)
	}
	addrs, _ := iface.Addrs()
	for _, addr := range addrs {
		a, _, _ := net.ParseCIDR(addr.String())
		if a.To4() != nil && a.IsPrivate() {
			ip = a.String()
		}
	}
	if ip == "" {
		log.Fatal("no Wi-Fi address")
	}
	key := text("key")
	if len(key) != 48 {
		log.Fatal("bad key")
	}

	go home(ip)
	srv := http.Server{Addr: ip + ":8787", ReadTimeout: 5 * time.Second, WriteTimeout: 18 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		remote := net.ParseIP(host)
		if (!remote.IsPrivate() && !remote.IsLoopback()) || len(parts) != 2 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(key)) != 1 {
			http.NotFound(w, r)
			return
		}
		s := parts[1]
		if r.Method == "GET" && s == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, text("remote.html"))
			return
		}
		if r.Method == "GET" && s == "status" {
			io.WriteString(w, "Ready")
			return
		}
		if r.Method != "POST" {
			if s == "voice" {
				log.Printf("Jarvis request from %s: wrong method %s", host, r.Method)
			}
			w.WriteHeader(405)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			w.WriteHeader(403)
			return
		}
		if s == "remember" {
			var track struct{ Name, Link string }
			if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&track) != nil {
				http.Error(w, "Invalid track", 400)
				return
			}
			if err := rememberTrack(track.Name, track.Link); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			io.WriteString(w, "Saved. Say Play "+songName(track.Name)+".")
			return
		}
		if s == "songs" || s == "pick" || s == "probe" {
			var m struct {
				Q     string
				Index int
			}
			if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&m) != nil {
				w.WriteHeader(400)
				return
			}
			var id uint64
			if s != "songs" {
				id = atomic.AddUint64(&sequence, 1)
			}
			songs := findMusic(m.Q)
			if id != 0 && id != atomic.LoadUint64(&sequence) {
				io.WriteString(w, "Superseded")
				return
			}
			if s == "songs" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(songs)
				return
			}
			sendSong(r.Context(), w, songs, m.Index, s == "probe", id)
			return
		}
		var command string
		if s == "voice" {
			reply := &voiceReply{ResponseWriter: w}
			w = reply
			defer reply.speak()
			var body struct{ Command, Alternative string }
			if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body) != nil {
				log.Printf("Jarvis request from %s: invalid JSON", host)
				http.Error(w, "Jarvis needs a JSON field named command with your Provided Input.", 400)
				return
			}
			if hasHindi.MatchString(body.Command) {
				reply.hindi = true
				mapped := hindiIntent(body.Command)
				if mapped == "" {
					io.WriteString(w, hindiFact(r.Context(), body.Command))
					return
				}
				body.Command = mapped
			}
			input := prepareVoice(body.Command)
			if input.Clarification != "" && strings.TrimSpace(body.Command) != "" {
				io.WriteString(w, input.Clarification)
				return
			}
			command = input.Command
			if command == "" {
				log.Printf("Jarvis request from %s: empty command", host)
				http.Error(w, "No command received. Set command to Provided Input in Shortcuts.", 400)
				return
			}
			log.Printf("Jarvis request from %s: input received", host)
			switch wordCommand(command) {
			case "train my wake word", "train my wake words", "train my wakeword":
				if act("wake-enroll") != nil {
					io.WriteString(w, "The headset microphone isn't ready for training.")
					return
				}
				quietPlaybackReply(w)
				io.WriteString(w, "Say Hey Jarvis after the first two beeps, then Hi Jarvis after each of the last two.")
				return
			case "test my mic", "test my mike", "test my microphone", "mic test", "microphone test", "test mic":
				if act("mic-check") != nil {
					io.WriteString(w, "The USB microphone isn't ready yet.")
					return
				}
				quietPlaybackReply(w)
				io.WriteString(w, "Speak for six seconds after the beep.")
				return
			}
			if value, ok := calculate(command); ok {
				io.WriteString(w, formatCalculation(value))
				return
			}
			if action, clarification := clockIntent(command); action != "" || clarification != "" {
				if action != "" {
					var err error
					clarification, err = actClock(action)
					if err != nil {
						clarification = "I couldn't reach the clock on the TV. Try again."
					}
				}
				io.WriteString(w, clarification)
				return
			}
			if location, ok := weatherLocation(command); ok {
				io.WriteString(w, currentWeather(r.Context(), location))
				return
			}
			if target, watch := youtubeRequest(command); watch && playbackVoice(wordCommand(command)) == "" && !questionBeginning.MatchString(command) {
				serial := atomic.AddUint64(&sequence, 1)
				var video string
				var err error
				if youtubeID.MatchString(target) && strings.Contains(command, "/") {
					video = target
				} else {
					video, err = lookupYoutube(r.Context(), target)
				}
				if serial != atomic.LoadUint64(&sequence) {
					io.WriteString(w, "Superseded")
					return
				}
				if err != nil {
					io.WriteString(w, "I couldn't find a playable YouTube result. Try the video link.")
					return
				}
				if act("watch:"+video) != nil {
					io.WriteString(w, "I couldn't open the YouTube player.")
					return
				}
				quietPlaybackReply(w)
				io.WriteString(w, "Opening YouTube video.")
				return
			}
			if song := strings.TrimSpace(command); song != "" {
				if strings.HasPrefix(strings.ToLower(song), "play ") {
					song = strings.TrimSpace(song[5:])
				}
				if spotifyTrackID(song) != "" {
					sendSong(r.Context(), w, findMusic(song), 0, false, atomic.AddUint64(&sequence, 1))
					return
				}
			}
			s = strings.Trim(strings.ToLower(command), " .?!")
			if s == "open spotify" || s == "spotify" || s == "open spotify tv" || s == "play spotify" {
				if act("spotify") != nil {
					http.Error(w, "Spotify TV unavailable", 503)
				} else {
					io.WriteString(w, "Opened Spotify TV")
				}
				return
			}
			if control := playbackVoice(s); control != "" {
				if control == "stop" || control == "pause" {
					atomic.AddUint64(&sequence, 1)
				}
				if err := act(control); err != nil {
					http.Error(w, "Jarvis couldn't send the playback control. Try again.", http.StatusServiceUnavailable)
					return
				}
				if control == "play" || control == "next" || control == "previous" {
					quietPlaybackReply(w)
				}
				reply := map[string]string{"stop": "Stop sent.", "pause": "Pause sent.", "play": "Resume sent.", "next": "Next track sent.", "previous": "Previous track sent."}
				io.WriteString(w, reply[control])
				return
			}
			if strings.HasPrefix(s, "play ") && s != "play store" {
				q := strings.TrimPrefix(s, "play ")
				q = strings.TrimSuffix(q, " on tv")
				q = strings.TrimPrefix(q, "original ")
				q = strings.TrimSuffix(q, " original version")
				q = strings.TrimSuffix(q, " original")
				q = strings.TrimPrefix(q, "the song ")
				q = strings.TrimPrefix(q, "song ")
				q = strings.TrimSuffix(q, " on spotify")
				id := atomic.AddUint64(&sequence, 1)
				q = romanSong(q)
				songs := findMusic(q)
				if id != atomic.LoadUint64(&sequence) {
					io.WriteString(w, "Superseded")
					return
				}
				if len(songs) == 0 || !exact(q, songs[0]) {
					io.WriteString(w, "No exact recording found. Try the title and artist or choose on the remote.")
					return
				}
				ctx := r.Context()
				if remote.IsLoopback() && len(body.Alternative) <= 384 {
					ctx = context.WithValue(ctx, voiceMusicRetry{}, body.Alternative)
				}
				sendSong(ctx, w, songs, 0, false, id)
				return
			}
			if song := findMusic(s); len(song) == 1 && strings.HasPrefix(song[0].URL, "spotify:track:") {
				sendSong(r.Context(), w, song, 0, false, atomic.AddUint64(&sequence, 1))
				return
			}
			aliases := map[string]string{"volume up": "louder", "volume down": "quieter", "turn on": "wake", "turn off": "sleep", "open youtube": "youtube", "play store": "store", "unmute": "mute", "go back": "back", "go home": "home", "ok": "select", "resume": "play"}
			if a, ok := aliases[s]; ok {
				s = a
			}
			if _, known := keys[s]; !known && s != "youtube" && s != "store" {
				log.Printf("Jarvis request from %s: question", host)
				io.WriteString(w, answer(r.Context(), command))
				return
			}
		}
		if _, ok := keys[s]; !ok && s != "youtube" && s != "store" {
			w.WriteHeader(400)
			io.WriteString(w, askForMore(command))
			return
		}
		if s == "home" || s == "sleep" || s == "pause" || s == "youtube" {
			atomic.AddUint64(&sequence, 1)
		}
		if e := act(s); e != nil {
			log.Print("action failed: ", e)
			w.WriteHeader(503)
			io.WriteString(w, "TV busy")
			return
		}
		io.WriteString(w, "OK")
	})
	local := &http.Server{Addr: "127.0.0.1:8787", Handler: srv.Handler, ReadTimeout: srv.ReadTimeout, WriteTimeout: srv.WriteTimeout, IdleTimeout: srv.IdleTimeout, MaxHeaderBytes: srv.MaxHeaderBytes}
	go func() {
		if err := local.ListenAndServe(); err != nil {
			log.Printf("Jarvis on-device listener: %v", err)
		}
	}()
	log.Fatal(srv.ListenAndServe())
}

func sendSong(ctx context.Context, w http.ResponseWriter, songs []Song, index int, test bool, id uint64) {
	if index < 0 || index >= len(songs) {
		http.Error(w, "No music match", 404)
		return
	}
	v := songs[index]
	if v.Source == "Spotify TV" {
		if test {
			http.Error(w, "Spotify needs sign-in", 409)
			return
		}
		token := strconv.FormatUint(id, 10)
		announcing := strings.HasPrefix(v.URL, "spotify:search:") && !spotifySearchCached(v) && id == atomic.LoadUint64(&sequence) &&
			act("spotify:pending:"+token+":"+v.URL) == nil
		v = resolveSpotifySearch(ctx, v)
		if ctx.Err() != nil || id != atomic.LoadUint64(&sequence) {
			quietPlaybackReply(w)
			io.WriteString(w, "Superseded")
			return
		}
		action := v.URL
		if announcing {
			action = "spotify:resolved:" + token + ":" + action
		}
		if act(action) != nil {
			http.Error(w, "Spotify TV unavailable", 503)
			return
		}
		quietPlaybackReply(w)
		if strings.HasPrefix(v.URL, "spotify:track:") {
			io.WriteString(w, "Sent track to Spotify: "+v.Title)
		} else {
			io.WriteString(w, "Searching for the recording in Spotify.")
		}
		return
	}
	prefix := "music:"
	if test {
		prefix = "check:"
	}
	if strings.ContainsAny(v.URL, "\r\n") || act(prefix+v.URL) != nil {
		http.Error(w, "Music unavailable", 503)
		return
	}
	if !test {
		quietPlaybackReply(w)
	}
	io.WriteString(w, "Loading "+v.Title+" ("+v.Source+")")
}
