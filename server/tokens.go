package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// watchTokens reloads the token file on SIGHUP and whenever its modification
// time or size changes, so new or removed tokens apply without a restart.
func (s *server) watchTokens(path string) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	last := fileStamp(path)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-hup:
		case <-tick.C:
			if fileStamp(path) == last {
				continue
			}
		}
		last = fileStamp(path)
		if err := s.loadTokens(path); err != nil {
			log.Printf("reload tokens: %v", err)
		}
	}
}

func fileStamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fi.ModTime().String() + "/" + strconv.FormatInt(fi.Size(), 10)
}

// addToken generates a random token, appends "token name" to the token file
// (creating it root:gotunnel 0640 if needed) and returns the token.
func addToken(path, name string) (string, error) {
	if name == "" || strings.ContainsAny(name, " \t\r\n#") {
		return "", errors.New("token name must be a single word without spaces or #")
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)

	_, statErr := os.Stat(path)
	created := os.IsNotExist(statErr)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o640)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if created {
		if g, err := user.LookupGroup("gotunnel"); err == nil {
			if gid, err := strconv.Atoi(g.Gid); err == nil {
				f.Chown(-1, gid)
			}
		}
	}
	// Start on a new line if the file doesn't end with one.
	line := tok + " " + name + "\n"
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			line = "\n" + line
		}
	}
	if _, err := f.WriteString(line); err != nil {
		return "", err
	}
	return tok, f.Close()
}
