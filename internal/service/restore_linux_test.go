package service

import (
	"easytier.desktop/internal/domain"
	"testing"
)

func TestManualStopOverridesSameBootAutoconnect(t *testing.T) {
	profiles := []domain.Profile{{ID: "p", Autoconnect: true}, {ID: "q", Autoconnect: true}, {ID: "r"}}
	saved := desired{Networks: map[string]bool{"p": false, "q": true, "r": true}, BootID: "boot-a"}
	if got := recoveryTargets(profiles, saved, "boot-a"); len(got) != 2 || got[0].ID != "q" || got[1].ID != "r" {
		t.Fatal(got)
	}
	if got := recoveryTargets(profiles, saved, "boot-b"); len(got) != 2 || got[0].ID != "p" || got[1].ID != "q" {
		t.Fatal(got)
	}
}
