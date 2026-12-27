package version

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestVersionPins(t *testing.T) {
	file := "../../build/lock.json"
	if Portable {
		if !regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.[1-9][0-9]*$`).MatchString(Desktop) {
			t.Fatal("expected upstream version and positive desktop revision", Desktop)
		}
		file = "../../patches/upstream-rpc/v" + Core + "/provenance.json"
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var pin struct {
		Version string `json:"version"`
		Core    string `json:"easytier_version"`
		Desktop string `json:"product_version"`
	}
	if err = json.Unmarshal(b, &pin); err != nil {
		t.Fatal(err)
	}
	if Portable && pin.Version != Core || !Portable && (pin.Core != Core || pin.Desktop != Desktop) {
		t.Fatalf("%s does not match desktop %s / core %s", file, Desktop, Core)
	}
}
