// Package config reads config.txt, the settings file on the Kindle's USB storage.
//
//	token = <Readwise access token>
//	feed = yes                      # post new sessions to the Readwise feed (default no)
//	link <Kindle book id> = <Readwise book id>
package config

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Config is what config.txt says.
type Config struct {
	Token string
	Feed  bool
	Links map[string]int // Kindle book id → Readwise book id, for books the lookup can't settle
}

// Parse reads the file. Errors name the line but never repeat it, since it may hold the token.
func Parse(r io.Reader) (Config, error) {
	c := Config{Links: map[string]int{}}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			return c, fmt.Errorf("config.txt line %d: expected name = value", n)
		}
		name, value = strings.TrimSpace(name), unquote(strings.TrimSpace(value))
		fields := strings.Fields(name)
		switch {
		case name == "token":
			c.Token = value
		case name == "feed":
			switch strings.ToLower(value) {
			case "yes", "true", "on":
				c.Feed = true
			case "no", "false", "off":
				c.Feed = false
			default:
				return c, fmt.Errorf("config.txt line %d: feed is yes or no", n)
			}
		case len(fields) == 2 && fields[0] == "link":
			id, err := strconv.Atoi(value)
			if err != nil || id <= 0 {
				return c, fmt.Errorf("config.txt line %d: a link needs a Readwise book number", n)
			}
			c.Links[fields[1]] = id
		default:
			return c, fmt.Errorf("config.txt line %d: unknown setting", n)
		}
	}
	return c, sc.Err()
}

// unquote drops one pair of quotes around a value, as a .env file or a copy from one has them.
func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}
