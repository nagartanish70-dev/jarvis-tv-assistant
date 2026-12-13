package main

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

var input = bufio.NewReader(os.Stdin)

func act(s string) error {
	if _, ok := keys[s]; !ok && s != "wake-enroll" && s != "mic-check" && s != "youtube" && s != "store" && s != "stop" && !strings.HasPrefix(s, "say:") && s != "spotify" && !strings.HasPrefix(s, "watch:") && !strings.HasPrefix(s, "spotify:search:") && !strings.HasPrefix(s, "spotify:track:") && !strings.HasPrefix(s, "spotify:pending:") && !strings.HasPrefix(s, "spotify:resolved:") && !strings.HasPrefix(s, "music:https://") && !strings.HasPrefix(s, "check:https://") {
		return errors.New("unknown")
	}
	r, err := exchange(s)
	if err != nil {
		return err
	}
	if r != "ok" {
		return errors.New("action unavailable")
	}
	return nil
}

func actClock(command string) (string, error) {
	result, err := exchange("clock:" + command)
	if err != nil {
		return "", err
	}
	payload, ok := strings.CutPrefix(result, "clock:")
	if !ok {
		return "", errors.New("clock unavailable")
	}
	reply, err := base64.StdEncoding.DecodeString(payload)
	return string(reply), err
}

func exchange(s string) (string, error) {
	if !gate.TryLock() {
		return "", errors.New("busy")
	}
	defer gate.Unlock()
	fmt.Println("ACTION:" + s)
	r, e := input.ReadString(10)
	return strings.TrimSpace(r), e
}
