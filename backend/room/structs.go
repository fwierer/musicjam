package room

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaxRoomNameLength = 40

var (
	ErrRoomNameTooLong = fmt.Errorf("room name can be at most %d characters", MaxRoomNameLength)
	ErrQueueEmpty      = errors.New("queue is empty")
	ErrSongChanged     = errors.New("current song has changed")
)

// Song in a room's queue
type Song struct {
	ID      string `json:"id"`
	VideoID string `json:"videoId"`
	Title   string `json:"title"`
	Channel string `json:"channel"`
}

// CleanRoomName trims spaces around an optional room name, defaulting to "{hostName}'s Jam"
func CleanRoomName(roomName, hostName string) (string, error) {
	roomName = strings.TrimSpace(roomName)
	if roomName == "" {
		return hostName + "'s Jam", nil
	}
	if utf8.RuneCountInString(roomName) > MaxRoomNameLength {
		return "", ErrRoomNameTooLong
	}
	return roomName, nil
}
