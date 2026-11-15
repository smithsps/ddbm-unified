package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEveryRoomNameIsAValidChannelName(t *testing.T) {
	for _, name := range RoomNames {
		if name == "" || name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 100 {
			t.Errorf("invalid name %q", name)
		}
	}
}

func TestRoomNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range RoomNames {
		if seen[name] {
			t.Errorf("duplicate %q", name)
		}
		seen[name] = true
	}
}

func TestRoomNameUsesThePickedIndex(t *testing.T) {
	for i, want := range RoomNames {
		got := RoomName(func(n int) int {
			if n != len(RoomNames) {
				t.Fatalf("pick range = %d", n)
			}
			return i
		})
		if got != want {
			t.Fatalf("name = %q, want %q", got, want)
		}
	}
}

func TestAnOwnerRoomNameIsCappedAtOneHundredCharacters(t *testing.T) {
	if got := OwnerRoomName("Alice"); got != "Alice's room" {
		t.Fatal(got)
	}
	if got := OwnerRoomName(strings.Repeat("界", 101)); !utf8.ValidString(got) || utf8.RuneCountInString(got) != 100 {
		t.Fatalf("name = %q", got)
	}
}
