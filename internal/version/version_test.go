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
	file := "../../build/lock.json"
	if Portable {
		file = "../../patches/upstream-rpc/v" + Core + "/provenance.json"
	}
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
		Core    string `json:"easytier_version"`
	}
	if err = json.Unmarshal(b, &pin); err != nil {
		t.Fatal(err)
	}
	if !Portable && (pin.Helper.Major != protocol.Major || pin.Helper.Minor != protocol.Minor) {
		t.Fatalf("%s does not match helper protocol %d.%d", file, protocol.Major, protocol.Minor)
	}
	if Portable && pin.Version != Core || !Portable && pin.Core != Core {
		t.Fatalf("%s does not match core %s", file, Core)
	}
}
