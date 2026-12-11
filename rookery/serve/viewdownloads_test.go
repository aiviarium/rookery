package serve_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/release"
)

// A call the release view makes to download a program answers its bytes, and
// the details of the build beside them in the Sparrow-Output header, as a
// renderer saves the file and draws the rest
// (rookery.clients.views.downloads_drawn).
func TestReleaseDownloadAnswersBytesAndDetails(t *testing.T) {
	e := testenv.New(t)
	o := e.ServeOptions()
	prog := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(prog, []byte("made-up program"), 0o755); err != nil {
		t.Fatal(err)
	}
	o.Release = release.New("2.0.0", prog, t.TempDir())
	e.Serve(o, true)
	cli := e.Client(testenv.AdminToken)
	e.Eventually("the hub lists rookery.release", func() bool { return testenv.Sees(cli, "rookery.release") })
	srv := e.Bridge()

	body := `{"os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `"}`
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/sparrow/call/rookery.release/download", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testenv.AdminToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(got) != "made-up program" {
		t.Fatalf("the download: %d %q", resp.StatusCode, got)
	}
	var out struct {
		Build struct {
			OS, Arch, SHA256 string
			Size             uint64
		}
	}
	if err := json.Unmarshal([]byte(resp.Header.Get("Sparrow-Output")), &out); err != nil {
		t.Fatalf("the header %q: %v", resp.Header.Get("Sparrow-Output"), err)
	}
	if out.Build.OS != runtime.GOOS || out.Build.Arch != runtime.GOARCH || out.Build.Size != uint64(len(got)) || out.Build.SHA256 == "" {
		t.Fatalf("the build beside the bytes: %+v", out.Build)
	}
}
