package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// myzmx update: brings the folder MyZMX was installed from to the latest release, with git or,
// for one that was downloaded, with that release's files. Its install.sh does the rest: it
// installs the version it names, so it is the folder that has to be new.

var releaseName = regexp.MustCompile(`^v\d+(\.\d+)+$`)

func repoURL() string {
	if u := os.Getenv("MYZMX_REPO"); u != "" { // the tests'
		return u
	}
	return "https://github.com/StanHXY/MyZMX"
}

func cmdUpdate(version string) int {
	root, err := homeFolder()
	if err != nil {
		return fail(err.Error())
	}
	latest, err := latestRelease()
	if err != nil {
		return fail(err.Error())
	}
	if version == latest && wants(root) == latest {
		did("this is the latest:", version)
		return 0
	}
	fmt.Println("  " + dim.f + version + " → " + reset + bright.f + bold + latest + reset + faint.f + "   " + root + reset)
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		err = shown("git", "-C", root, "pull", "--ff-only")
		if err != nil {
			return fail("git couldn't bring " + root + " up to date; what it says is above. Nothing was changed.")
		}
	} else if err := replaceFiles(root, latest); err != nil {
		return fail("couldn't get " + latest + ": " + err.Error())
	}
	if err := shown("bash", filepath.Join(root, "install.sh")); err != nil {
		return fail("install.sh didn't finish; what it says is above")
	}
	fmt.Println("MyZMX windows that are open stay as they were until you open them again.")
	return 0
}

// homeFolder is the folder this program was installed from: it is run from its bin/.
func homeFolder() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	root := filepath.Dir(filepath.Dir(exe))
	if err != nil || wants(root) == "" {
		return "", errors.New("this MyZMX isn't in the folder it was installed from. Install it again: " + repoURL() + "#install")
	}
	return root, nil
}

// wants is the version a folder's install.sh installs.
func wants(root string) string {
	b, _ := os.ReadFile(filepath.Join(root, "install.sh"))
	if m := regexp.MustCompile(`(?m)^MYZMX_VERSION="\$\{MYZMX_VERSION:-(v[\d.]+)\}"`).FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// latestRelease is where GitHub's "latest" leads. curl knows the proxies, as install.sh's does.
func latestRelease() (string, error) {
	out, err := exec.Command("curl", "-fsSLI", "-m", "20", "-o", os.DevNull, "-w", "%{url_effective}", repoURL()+"/releases/latest").Output()
	if v := path.Base(strings.TrimSpace(string(out))); err == nil && releaseName.MatchString(v) {
		return v, nil
	}
	return "", errors.New("couldn't ask GitHub for the latest version. Is there a network?")
}

// replaceFiles puts a release's files in the place of the folder's. They are all here before
// the first one is moved.
func replaceFiles(root, version string) error {
	tmp, err := os.MkdirTemp(root, ".new.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	ball, src := filepath.Join(tmp, "src.tar.gz"), filepath.Join(tmp, "src")
	os.Mkdir(src, 0o755)
	if err := shown("curl", "-fsSL", "-m", "120", "-o", ball, repoURL()+"/archive/refs/tags/"+version+".tar.gz"); err != nil {
		return errors.New("the download failed")
	}
	if err := shown("tar", "xzf", ball, "--strip-components=1", "-C", src); err != nil {
		return errors.New("the download can't be unpacked")
	}
	if got := wants(src); got != version {
		return errors.New("the download isn't that version")
	}
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if e.IsDir() {
			return os.MkdirAll(filepath.Join(root, rel), 0o755)
		}
		return os.Rename(p, filepath.Join(root, rel))
	})
}

// shown runs a command whose output is the user's to see.
func shown(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
