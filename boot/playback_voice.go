package main

import (
	"regexp"
	"strings"
)

var playbackPlatform = regexp.MustCompile(` (?:on|in) (?:the )?(?:tv|spotify|youtube)(?: app)?$`)
var stopVoice = regexp.MustCompile(`^stop(?: (?:playing|playback|it|(?:the |this )?(?:music|song|track|video)))?(?: (?:the |this )?(?:music|song|track|video|it))?$`)
var pauseVoice = regexp.MustCompile(`^pause(?: (?:playing|playback|it|(?:the |this )?(?:music|song|track|video)))?(?: (?:the |this )?(?:music|song|track|video|it))?$`)
var resumeVoice = regexp.MustCompile(`^(?:(?:resume|continue)(?: (?:playing|playback|it|(?:the |this )?(?:music|song|track|video)))?|(?:keep|carry on) playing|play it|unpause)(?: (?:the |this )?(?:music|song|track|video|it))?$`)
var nextVoice = regexp.MustCompile(`^(?:skip(?: (?:to )?(?:the )?next)?|next|play (?:the )?next)(?: (?:this |the )?(?:song|track|video|one|it))?$`)
var previousVoice = regexp.MustCompile(`^(?:previous|last|(?:play|go back to) (?:the )?previous)(?: (?:song|track|video|one))?$`)

// Media controls are matched before interpreting "play ..." as a new song search.
func playbackVoice(command string) string {
	command = strings.Trim(strings.ToLower(command), " .?!,")
	command = strings.TrimRight(command, " ,")
	command = strings.TrimSpace(playbackPlatform.ReplaceAllString(command, ""))
	switch {
	case stopVoice.MatchString(command):
		return "stop"
	case pauseVoice.MatchString(command):
		return "pause"
	case resumeVoice.MatchString(command):
		return "play"
	case nextVoice.MatchString(command):
		return "next"
	case previousVoice.MatchString(command):
		return "previous"
	default:
		return ""
	}
}
