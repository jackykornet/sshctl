package catalog

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sshctl/sshctl/internal/config"
)

func TestRecordUpdateCheckIsCachedInState(t *testing.T) {
	tr := newTree(t, true, "")
	tr.seed(t, config.New())
	if got, err := tr.cat.UpdateCheck(); err != nil || got != nil {
		t.Fatalf("UpdateCheck before any check = %v, %v; want nil", got, err)
	}
	at := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)
	if err := tr.cat.RecordUpdateCheck("v0.8.0", at); err != nil {
		t.Fatal(err)
	}
	got, err := tr.cat.UpdateCheck()
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Latest != "v0.8.0" || !got.CheckedAt.Equal(at) {
		t.Errorf("UpdateCheck = %+v, want v0.8.0 at %v", got, at)
	}
	b, err := os.ReadFile(config.StatePath(tr.cfg))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"updateCheck"`) || !strings.Contains(string(b), `"checkedAt": "2026-12-14T09:30:00Z"`) {
		t.Errorf("state.json does not hold the check:\n%s", b)
	}
	b, err = os.ReadFile(tr.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "updateCheck") {
		t.Errorf("config.json holds the check, which belongs to this machine:\n%s", b)
	}
}
