package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var clockKind = regexp.MustCompile(`\b(alarm|timer)\b`)
var clockCancel = regexp.MustCompile(`^(?:(?:turn off|stop|cancel|clear|delete|dismiss|disable|switch off|turn) (?:the |my )?(?:alarm|timer)(?: off)?|(?:the |my )?(?:alarm|timer) off)$`)
var clockStatus = regexp.MustCompile(`^(?:(?:is|when|what time|what's|what is|how much|how long|check|show|list)\b.*\b(?:alarm|timer)\b.*|(?:the |my )?(?:alarm|timer) (?:status|remaining|time left))$`)
var timerTransport = regexp.MustCompile(`^(pause|resume|continue) (?:the |my )?timer$`)
var clockSetup = regexp.MustCompile(`^(?:(?:set(?: up)?|start|add|create|turn on) (?:(?:a|an|the|my) )?)?(?:([a-z0-9: .-]+) )?(alarm|timer)(?: (.+))?$`)
var wakeAlarm = regexp.MustCompile(`^(?:wake me(?: up)?|remind me to wake up) (.+)$`)
var durationPart = regexp.MustCompile(`^([a-z0-9]+(?: [a-z0-9]+){0,3}?)\s*(seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h|days?|d)\b`)
var clockDigits = regexp.MustCompile(`^(\d{1,2})(?::(\d{1,2}))?\s*(am|pm)?$`)
var timeMeridian = regexp.MustCompile(`\s*(am|pm)$`)
var spokenMeridian = regexp.MustCompile(`\b([ap]) +m\b`)
var clockNumberWords = map[string]int{
	"zero": 0, "oh": 0, "a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5,
	"six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12,
	"thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19,
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

func clockNumber(value string) (int, bool) {
	if n, err := strconv.Atoi(value); err == nil {
		return n, n >= 0 && n <= 604800
	}
	head, tail, split := strings.Cut(value, " ")
	first, ok := clockNumberWords[head]
	if !split || !ok {
		return first, ok
	}
	second, ok := clockNumberWords[tail]
	return first + second, ok && (first >= 20 || head == "oh") && second < 10
}

func clockDuration(value string) (int, bool) {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(strings.TrimPrefix(value, "for "), "in ")
	value = strings.NewReplacer("-", " ", ",", " ", "half an hour", "30 minutes", "half a minute", "30 seconds").Replace(value)
	total := 0
	for value != "" {
		value = strings.TrimPrefix(strings.TrimSpace(value), "and ")
		match := durationPart.FindStringSubmatch(value)
		if match == nil {
			return 0, false
		}
		n, ok := clockNumber(strings.TrimSpace(match[1]))
		if !ok {
			return 0, false
		}
		switch match[2][0] {
		case 'm':
			if n > 10080 {
				return 0, false
			}
			n *= 60
		case 'h':
			if n > 168 {
				return 0, false
			}
			n *= 3600
		case 'd':
			if n > 7 {
				return 0, false
			}
			n *= 86400
		}
		total += n
		if total > 604800 {
			return 0, false
		}
		value = strings.TrimSpace(value[len(match[0]):])
	}
	return total, total > 0
}

func clockTime(value string) (int, int, string, bool) {
	day := "next"
	parts := strings.Fields(strings.TrimSpace(value))
	var timeParts []string
	for _, part := range parts {
		switch part {
		case "at", "for":
		case "today", "tomorrow":
			day = part
		default:
			timeParts = append(timeParts, part)
		}
	}
	value = strings.Join(timeParts, " ")
	var hour, minute int
	var meridian string
	use24Hour := false
	if m := clockDigits.FindStringSubmatch(value); m != nil {
		hour, _ = strconv.Atoi(m[1])
		minute, _ = strconv.Atoi(m[2])
		meridian = m[3]
		use24Hour = m[2] != "" && (hour > 12 || strings.HasPrefix(m[1], "0"))
	} else {
		if m := timeMeridian.FindStringSubmatch(value); m != nil {
			meridian = m[1]
			value = strings.TrimSpace(value[:len(value)-len(m[0])])
		}
		if n, ok := clockNumber(value); ok {
			hour = n
		} else if head, tail, split := strings.Cut(value, " "); split {
			var validHour, validMinute bool
			hour, validHour = clockNumber(head)
			minute, validMinute = clockNumber(strings.TrimSuffix(tail, " o'clock"))
			if !validHour || !validMinute {
				return 0, 0, day, false
			}
		} else if value == "noon" || value == "midnight" {
			if value == "noon" {
				hour = 12
			}
			use24Hour = true
		} else {
			return 0, 0, day, false
		}
	}
	if meridian != "" {
		if hour < 1 || hour > 12 {
			return 0, 0, day, false
		}
		hour %= 12
		if meridian == "pm" {
			hour += 12
		}
	}
	return hour, minute, day, (use24Hour || meridian != "") && hour < 24 && minute < 60
}

// clockIntent returns a board command or a clarification when a clock request is incomplete.
func clockIntent(input string) (action, clarification string) {
	input = strings.NewReplacer("a.m.", "am", "p.m.", "pm", "a.m", "am", "p.m", "pm",
		"’", "'", " o'clock", "").Replace(strings.ToLower(input))
	input = spokenMeridian.ReplaceAllString(input, "${1}m")
	input = strings.Trim(input, " .?!")
	input = factPreamble.ReplaceAllString(input, "")
	switch input {
	case "time", "time now", "current time", "what time is it", "what's the time", "whats the time", "what is the time":
		return "time", ""
	case "date", "date today", "day today", "today's date", "what day is it", "what day is today", "what is today's date", "what's the date today", "what's the date":
		return "date", ""
	}
	if input == "snooze" || input == "snooze alarm" || input == "snooze the alarm" {
		return "snooze", ""
	}
	if m := timerTransport.FindStringSubmatch(input); m != nil {
		if m[1] == "pause" {
			return "pause,timer", ""
		}
		return "resume,timer", ""
	}
	var kind, value string
	if m := wakeAlarm.FindStringSubmatch(input); m != nil {
		kind, value = "alarm", m[1]
	} else {
		m := clockKind.FindStringSubmatch(input)
		if m == nil {
			return "", ""
		}
		kind = m[1]
		switch {
		case clockCancel.MatchString(input):
			return "cancel," + kind, ""
		case clockStatus.MatchString(input) && !strings.HasPrefix(input, "what is a ") && !strings.HasPrefix(input, "what is an "):
			return "status," + kind, ""
		}
		m = clockSetup.FindStringSubmatch(input)
		if m == nil {
			return "", ""
		}
		head := strings.TrimSpace(m[1])
		value = strings.TrimSpace(m[3])
		if head != "" {
			// A leading value must be a valid duration or clock time, not a song or topic.
			if _, ok := clockDuration(head); !ok {
				if _, _, _, ok := clockTime(head); !ok {
					return "", ""
				}
			}
			value = strings.TrimSpace(head + " " + value)
		}
	}
	if duration, ok := clockDuration(value); ok {
		return fmt.Sprintf("after,%s,%d", kind, duration), ""
	}
	if kind == "timer" {
		return "", "How long should the timer run? Say the duration, like five minutes."
	}
	if h, m, day, ok := clockTime(value); ok {
		return fmt.Sprintf("at,alarm,%d,%d,%s", h, m, day), ""
	}
	return "", "What time should the alarm ring? Say a time with A M or P M, like seven A M."
}
