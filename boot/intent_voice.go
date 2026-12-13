package main

import (
	"regexp"
	"strings"
)

type voiceInput struct {
	Command       string
	Clarification string
}

var wakeWords = regexp.MustCompile(`(?i)^(?:(?:hey|hi|hello|okay|ok)\s+)?jarvi(?:s|sh)(?: mode)?(?:[,:!]+\s*|\s+)`)
var politeStart = regexp.MustCompile(`(?i)^(?:(?:can|could|would|will) you\b[, ]+|please\b[, ]+|i(?:'d| would) like you to\b[, ]+|i want you to\b[, ]+)`)
var politeEnd = regexp.MustCompile(`(?i)[, ]+(?:please|thanks|thank you)[.!?]*$`)
var playStart = regexp.MustCompile(`(?i)^(?:please\s+)?(?:put on|listen to|i want to (?:hear|listen to|watch)|can i (?:hear|listen to|watch)|let me (?:hear|listen to|watch)|play me|watch|start playing|play the music called|play the track called|play the song called)\s+`)
var mediaSearch = regexp.MustCompile(`(?i)^(?:search (?:on )?(youtube|you tube|spotify) for|find on (youtube|you tube|spotify))\s+(.+)$`)
var questionLead = regexp.MustCompile(`(?i)^(?:can you tell me|could you tell me|do you know|tell me)\s+((?:who|what|where|when|why|how|which)\b.+)$`)
var questionImplied = regexp.MustCompile(`(?i)^(?:(?:current )?(?:prime minister|president|vice president|chief minister|chancellor|governor|mayor|ceo|chief executive officer) of .+|(?:the )?(?:capital(?: city)?|currency|population|largest city) of .+)$`)
var questionBeginning = regexp.MustCompile(`(?i)^(?:who|what|where|when|how|why|which)\b.+`)
var quickMediaSuffix = regexp.MustCompile(`(?i)\s+(?:on|using|in)\s+(?:the\s+)?(youtube|you tube|youtuber|spotify)(?:\s+(?:tv|app))?[.!?]*$`)
var appVerb = regexp.MustCompile(`(?i)^(?:launch|start|switch to|bring up) (spotify(?: tv)?|you ?tube|(?:google )?play store|(?:the )?(?:tv )?settings)$`)
var multipleActions = regexp.MustCompile(`(?i)(?:,\s*|\s+)\b(?:and then|then)\s+(?:play|stop|pause|resume|open|switch|turn|mute|unmute)\b`)
var volumePhrase = regexp.MustCompile(`(?i)^(?:turn|put) (?:the )?volume (up|down)$`)

var directPhrases = map[string]string{
	"pause playback": "pause", "pause spotify": "pause", "pause youtube": "pause",
	"stop spotify": "stop", "stop youtube": "stop", "stop the playback": "stop",
	"resume spotify": "resume", "resume youtube": "resume",
	"play again": "resume", "play the current song": "resume", "unpause music": "resume",
	"skip this song": "next", "skip this track": "next", "skip forward": "next",
	"go to the next song": "next", "go to the next track": "next",
	"go to the previous song": "previous", "go to the previous track": "previous",
	"turn it up": "louder", "make it louder": "louder", "raise the volume": "louder",
	"increase the volume": "louder", "increase volume": "louder", "sound up": "louder",
	"turn it down": "quieter", "make it quieter": "quieter", "lower the volume": "quieter",
	"decrease the volume": "quieter", "decrease volume": "quieter", "sound down": "quieter",
	"wake up": "wake", "wake up the tv": "wake", "wake the tv": "wake", "turn the tv on": "wake",
	"turn on the tv": "wake", "put the tv to sleep": "sleep", "turn off the tv": "sleep",
	"turn the tv off": "sleep", "turn the volume up": "louder", "turn the volume down": "quieter",
	"go to the home screen": "home", "open home": "home", "back to home": "home",
	"go to settings": "settings", "open settings": "settings", "open tv settings": "settings",
	"open the play store": "store", "open google play store": "store",
	"open you tube": "youtube", "you tube": "youtube",
	"play something on spotify": "spotify", "open the spotify app": "spotify",
}

func wordCommand(s string) string {
	return strings.ToLower(strings.Trim(s, " .,!?\u201c\u201d\u2018\u2019"))
}

// Treat the predictable parts of a request as commands and keep the full title/URL intact.
func prepareVoice(transcript string) voiceInput {
	input := parseVoice(transcript)
	if input.Clarification == "" {
		input.Command = sharedMusicCommand(input.Command)
	}
	return input
}

func parseVoice(transcript string) voiceInput {
	command := strings.Join(strings.Fields(strings.ReplaceAll(transcript, "\u00a0", " ")), " ")
	command = politeEnd.ReplaceAllString(wakeWords.ReplaceAllString(command, ""), "")
	command = collapseVoiceLoop(command)
	// Strip a question-shaped request only when what follows begins like an action.
	for i := 0; i < 3; i++ {
		candidate := politeStart.ReplaceAllString(command, "")
		if candidate == command {
			break
		}
		following := politeStart.ReplaceAllString(candidate, "")
		verb, _, _ := strings.Cut(strings.ToLower(following), " ")
		switch strings.Trim(verb, ".,!?") {
		case "play", "watch", "pause", "resume", "stop", "unpause", "next", "previous", "skip", "continue", "keep", "open", "launch", "find", "search", "start", "put", "turn", "wake", "go", "mute", "unmute", "tell", "show", "explain", "calculate", "define":
			command = candidate
		default:
			i = 3
		}
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return voiceInput{Clarification: "I didn't get a command. What would you like me to do?"}
	}
	key := wordCommand(command)
	if key == "help" || key == "what can you do" || key == "how do i use jarvis" {
		return voiceInput{Clarification: "I can play songs on Spotify, open videos on YouTube, control playback, check a city's weather, and answer fact or math questions."}
	}
	if key == "play something" || key == "play a song" || key == "play this" {
		return voiceInput{Clarification: "Which song should I play? Say its title, and the artist if you know it."}
	}
	if key == "find a video" || key == "play a video" || key == "youtube search" {
		return voiceInput{Clarification: "What should I look for on YouTube? Say play, then the title, then on YouTube."}
	}
	if k := directPhrases[key]; k != "" {
		return voiceInput{Command: k}
	}
	if multipleActions.MatchString(command) && !questionBeginning.MatchString(command) {
		return voiceInput{Clarification: "I can take one command at a time. Which one should I do first?"}
	}
	if m := volumePhrase.FindStringSubmatch(key); m != nil {
		if m[1] == "up" {
			return voiceInput{Command: "louder"}
		}
		return voiceInput{Command: "quieter"}
	}
	if m := questionLead.FindStringSubmatch(command); m != nil {
		return voiceInput{Command: m[1]}
	}
	if m := appVerb.FindStringSubmatch(key); m != nil {
		switch strings.ReplaceAll(m[1], " ", "") {
		case "youtube":
			return voiceInput{Command: "youtube"}
		case "spotify", "spotifytv":
			return voiceInput{Command: "spotify"}
		case "playstore", "googleplaystore":
			return voiceInput{Command: "store"}
		default:
			return voiceInput{Command: "settings"}
		}
	}
	if m := mediaSearch.FindStringSubmatch(command); m != nil {
		service := m[1]
		if service == "" {
			service = m[2]
		}
		return voiceInput{Command: canonicalPlatform("play " + strings.TrimRight(m[3], " !?") + " on " + service)}
	}
	if loc := playStart.FindStringIndex(command); loc != nil {
		title := strings.TrimSpace(command[loc[1]:])
		if strings.HasPrefix(key, "watch ") && !quickMediaSuffix.MatchString(title) {
			title += " on youtube"
		}
		return voiceInput{Command: canonicalPlatform("play " + title)}
	}
	if questionImplied.MatchString(key) {
		question := "What is the "
		if !strings.HasPrefix(strings.TrimPrefix(key, "the "), "capital") && !strings.HasPrefix(strings.TrimPrefix(key, "the "), "currency") && !strings.HasPrefix(strings.TrimPrefix(key, "the "), "population") && !strings.HasPrefix(strings.TrimPrefix(key, "the "), "largest city") {
			question = "Who is the "
		}
		if strings.HasPrefix(key, "the ") {
			command = command[4:]
		}
		return voiceInput{Command: question + command}
	}
	return voiceInput{Command: canonicalPlatform(command)}
}

func canonicalPlatform(command string) string {
	hit := quickMediaSuffix.FindStringSubmatchIndex(command)
	if hit == nil {
		return command
	}
	if questionBeginning.MatchString(command) {
		return command
	}
	platform := strings.ToLower(strings.ReplaceAll(command[hit[2]:hit[3]], " ", ""))
	if platform == "youtuber" {
		platform = "youtube"
	}
	prefix := strings.TrimSpace(command[:hit[0]])
	if prefix == "" {
		return command
	}
	return prefix + " on " + platform
}

func askForMore(command string) string {
	lower := wordCommand(command)
	switch {
	case strings.Contains(lower, "spotify"), strings.Contains(lower, "song"), strings.Contains(lower, "music"):
		return "Tell me the song title and artist, or say pause, resume, or stop."
	case strings.Contains(lower, "youtube"), strings.Contains(lower, "video"):
		return "Tell me the video title and say on YouTube, or paste a video link in the phone remote."
	default:
		return "I didn't catch what you wanted. Try play followed by a song title, or ask a specific question."
	}
}
