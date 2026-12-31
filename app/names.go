package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// A session's name is zmx's id for it, and zmx can't change that. A renamed session has the new
// name in a label (`a`): people see and use that one, everywhere, and the id goes on working, so
// what runs in it, and an agent that was told the old name, notice nothing. Inside MyZMX a
// session is always meant by its id. A pinned one has the label `p`. Both are the session's own,
// like its note: every computer that looks at it sees them, and they end with it.

// title is what people call it.
func (s *Session) title() string {
	if a := s.Labels["a"]; nameOK.MatchString(a) {
		return a
	}
	return s.Name
}

func (s *Session) pinned() bool { return s.Labels["p"] != "" }

// called finds the session someone means by a name: the one that shows it, or else the one
// whose id it is.
func called(ss []*Session, name string) *Session {
	var byID *Session
	for _, s := range ss {
		if s.title() == name {
			return s
		}
		if s.Name == name {
			byID = s
		}
	}
	return byID
}

// idFor is the id of the session a name means there, or the name itself when there is none:
// then it is for a new one. An id is never another session's new name (nameFree), so for one
// that is listed the labels needn't be read.
func (m *Machine) idFor(name string) string {
	if m.local() {
		for _, bin := range m.keepers() {
			out, _, _ := m.zmx(bin, 4*time.Second, "ls")
			ss, _ := parseLs(out)
			for _, s := range ss {
				if s.Name == name {
					return name
				}
			}
		}
	}
	ss, _, _ := m.sessions()
	if s := called(ss, name); s != nil {
		return s.Name
	}
	return name
}

// set changes one of our labels on a session; "" removes it.
func (m *Machine) set(s *Session, label, value string) error {
	_, errs, err := m.zmx(s.Bin, 5*time.Second, "set", s.Name, "zmxui_"+label+"="+value)
	if err != nil {
		return errors.New(firstLine(errs, "zmx set failed"))
	}
	return nil
}

func (m *Machine) setNote(s *Session, note string) error {
	return m.set(s, "n", b64(strings.TrimSpace(note)))
}

func (m *Machine) pin(s *Session, on bool) error {
	if on {
		return m.set(s, "p", "1")
	}
	return m.set(s, "p", "")
}

// rename gives a session another name; its first one, or none, takes the new one away.
func (m *Machine) rename(s *Session, name string) error {
	if name = strings.TrimSpace(name); name == "" || name == s.Name {
		return m.set(s, "a", "")
	}
	ss, _, err := m.sessions() // as it is now, not as it was drawn
	if err != nil {
		return err
	}
	if err := nameFree(ss, s, name); err != nil {
		return err
	}
	return m.set(s, "a", name)
}

// nameFree says why s can't have a name: it must mean one session only, there.
func nameFree(ss []*Session, s *Session, name string) error {
	if !nameOK.MatchString(name) {
		return errors.New("a name: letters, digits and . _ - only")
	}
	for _, o := range ss {
		switch {
		case o.Name == s.Name && o.Bin == s.Bin:
		case o.title() == name:
			return fmt.Errorf("there is a %s already", name)
		case o.Name == name:
			return firstName(o)
		}
	}
	return nil
}

func firstName(s *Session) error {
	return fmt.Errorf("%s was %s's first name, and still leads to it", s.Name, s.title())
}

// ---------------------------------------------------------------- zmx rename, pin, unpin

// theSession is the one a command names; "." is the one it runs in.
func theSession(m *Machine, name string) (*Session, error) {
	if name == "." {
		if name = os.Getenv("ZMX_SESSION"); name == "" {
			return nil, errors.New(`"." is the session you're in, and this shell isn't in one`)
		}
	}
	return find(m, name)
}

func did(what string, s string) {
	fmt.Println("  " + faint.f + what + " " + reset + bright.f + bold + s + reset)
}

func cmdRename(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	if len(args) != 2 {
		fmt.Println("usage: zmx rename [--host <pc>] <name|.> <new name>")
		return 2
	}
	s, err := theSession(m, args[0])
	if err != nil {
		return fail(err.Error())
	}
	if err := m.rename(s, args[1]); err != nil {
		return fail(err.Error())
	}
	name := strings.TrimSpace(args[1])
	if name == "" {
		name = s.Name
	}
	did(s.title()+" is now", name)
	return 0
}

func cmdPin(args []string, on bool) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	verb := "unpin"
	if on {
		verb = "pin"
	}
	if len(args) == 0 {
		fmt.Println("usage: zmx " + verb + " [--host <pc>] <name|.>...")
		return 2
	}
	code := 0
	for _, a := range args {
		s, err := theSession(m, a)
		if err == nil {
			err = m.pin(s, on)
		}
		if err != nil {
			code = fail(err.Error())
			continue
		}
		did(verb+"ned", s.title())
	}
	return code
}
