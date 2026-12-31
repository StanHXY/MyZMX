package app

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A folder with an old MyZMX in it, a GitHub that has a newer one, and `myzmx update`.
func TestUpdate(t *testing.T) {
	d := tempDir(t)
	run := func(dir, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return string(out)
	}
	program := func(v string) string {
		p := d + "/myzmx-" + v
		run("..", "go", "build", "-ldflags", "-X main.version="+v, "-o", p, "./cmd/myzmx")
		return p
	}
	script, _ := os.ReadFile("../install.sh")
	files := func(v string) map[string]string { // the source, as far as it matters here
		return map[string]string{"install.sh": strings.Replace(string(script), wants(".."), v, 1), "shell/zmx.zsh": "# " + v + "\n"}
	}
	write := func(root string, fs map[string]string) {
		for n, s := range fs {
			os.MkdirAll(filepath.Dir(root+"/"+n), 0o755)
			os.WriteFile(root+"/"+n, []byte(s), 0o755)
		}
	}
	ball := func(p string, fs map[string]string) {
		f, _ := os.Create(p)
		z := gzip.NewWriter(f)
		w := tar.NewWriter(z)
		for n, s := range fs {
			w.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(s))})
			w.Write([]byte(s))
		}
		w.Close()
		z.Close()
		f.Close()
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	// GitHub
	src := map[string]string{}
	for n, s := range files("v9.1.0") {
		src["MyZMX-9.1.0/"+n] = s
	}
	ball(d+"/src.tar.gz", src)
	build := "myzmx-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
	ball(d+"/"+build, map[string]string{"myzmx": read(program("v9.1.0")), "agent-linux-amd64": "a", "agent-linux-arm64": "b"})
	sum := sha256.Sum256([]byte(read(d + "/" + build)))
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v9.1.0", http.StatusFound)
		case "/releases/tag/v9.1.0":
		case "/archive/refs/tags/v9.1.0.tar.gz":
			http.ServeFile(w, r, d+"/src.tar.gz")
		case "/releases/download/v9.1.0/" + build:
			http.ServeFile(w, r, d+"/"+build)
		case "/releases/download/v9.1.0/" + build + ".sha256":
			fmt.Fprintln(w, fmt.Sprintf("%x", sum)+"  "+build)
		default:
			http.NotFound(w, r)
		}
	}))
	defer hub.Close()

	old := read(program("v9.0.0"))
	home := d + "/home"
	write(home, map[string]string{".local/share/myzmx/bin/zmx": "#!/bin/sh\necho zmx 1.0.2\n"})
	update := func(root, repo string) (string, error) { // through the link, as people run it
		os.MkdirAll(home+"/.local/bin", 0o755)
		os.Remove(home + "/.local/bin/myzmx")
		os.Symlink(root+"/bin/myzmx", home+"/.local/bin/myzmx")
		cmd := exec.Command(home+"/.local/bin/myzmx", "update")
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "MYZMX_REPO=" + repo, "no_proxy=*"}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	is := func(root, v string) {
		t.Helper()
		if got := run(".", root+"/bin/myzmx", "version"); got != "MyZMX "+v+"\n" {
			t.Error("the program is ", got)
		}
		if wants(root) != v || read(root+"/shell/zmx.zsh") != "# "+v+"\n" {
			t.Error("the folder is ", wants(root), read(root+"/shell/zmx.zsh"))
		}
		if left, _ := filepath.Glob(root + "/.new.*"); len(left) > 0 {
			t.Error("left behind: ", left)
		}
	}

	zip := d + "/MyZMX-main" // downloaded
	write(zip, files("v9.0.0"))
	write(zip, map[string]string{"bin/myzmx": old, "mine.txt": "mine"})
	if out, err := update(zip, "http://127.0.0.1:1"); err == nil || !strings.Contains(out, "Is there a network?") {
		t.Error(out)
	}
	is(zip, "v9.0.0")
	out, err := update(zip, hub.URL)
	if err != nil {
		t.Fatal(out)
	}
	is(zip, "v9.1.0")
	if read(zip+"/mine.txt") != "mine" {
		t.Error("a file of the user's is gone")
	}
	if out, err := update(zip, hub.URL); err != nil || !strings.Contains(out, "this is the latest") || strings.Contains(out, "==>") {
		t.Error(out)
	}

	origin, clone := d+"/origin", d+"/clone" // cloned
	write(origin, files("v9.0.0"))
	run(origin, "git", "init", "-q", "-b", "main")
	run(origin, "git", "add", "-A")
	run(origin, "git", "commit", "-qm", "old")
	run(d, "git", "clone", "-q", origin, clone)
	write(clone, map[string]string{"bin/myzmx": old})
	write(origin, files("v9.1.0"))
	run(origin, "git", "commit", "-qam", "new")
	write(clone, map[string]string{"shell/zmx.zsh": "changed by hand\n"})
	if out, err := update(clone, hub.URL); err == nil || !strings.Contains(out, "Nothing was changed") {
		t.Error(out)
	}
	if read(clone+"/shell/zmx.zsh") != "changed by hand\n" {
		t.Error("a change of the user's is gone")
	}
	run(clone, "git", "checkout", "-q", ".")
	if out, err := update(clone, hub.URL); err != nil {
		t.Error(out)
	}
	is(clone, "v9.1.0")

	stray := d + "/stray"
	write(stray, map[string]string{"bin/myzmx": old})
	if out, err := update(stray, hub.URL); err == nil || !strings.Contains(out, "Install it again") {
		t.Error(out)
	}
}
