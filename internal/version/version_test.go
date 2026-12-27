package version

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"easytier.desktop/internal/protocol"
)

func TestVersionPins(t *testing.T) {
	stable := regexp.MustCompile(`^(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}$`)
	if !stable.MatchString(Desktop) || !stable.MatchString(Core) {
		t.Fatalf("expected stable versions, got desktop %q and core %q", Desktop, Core)
	}
	file := "../../patches/upstream-rpc/v" + Core + "/provenance.json"
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var pin struct {
		Helper struct {
			Major int `json:"major"`
			Minor int `json:"minor"`
		} `json:"helper_protocol"`
		Version string `json:"version"`
	}
	if err = json.Unmarshal(b, &pin); err != nil {
		t.Fatal(err)
	}
	if pin.Version != Core {
		t.Fatalf("%s does not match core %s", file, Core)
	}
	file = "../../build/lock.json"
	b, err = os.ReadFile(file)
	if err != nil || json.Unmarshal(b, &pin) != nil {
		t.Fatal("invalid protocol lock")
	}
	if pin.Helper.Major != protocol.Major || pin.Helper.Minor != protocol.Minor {
		t.Fatalf("%s does not match helper protocol %d.%d", file, protocol.Major, protocol.Minor)
	}

}
