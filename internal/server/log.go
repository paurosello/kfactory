package server

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// logger writes "<date> <time>,<ms> <LEVEL> <message>",
// one line per message. Nothing logged here holds a header or a token; the tests check that.
type logger struct {
	mu   sync.Mutex
	w    io.Writer
	hook func(level, msg string) // tests capture the lines here
}

func (l *logger) log(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hook != nil {
		l.hook(level, msg)
	}
	if l.w != nil {
		now := time.Now()
		fmt.Fprintf(l.w, "%s,%03d %s %s\n", now.Format("2006-01-02 15:04:05"), now.Nanosecond()/1e6, level, msg)
	}
}

func (l *logger) info(format string, args ...any)    { l.log("INFO", format, args...) }
func (l *logger) warning(format string, args ...any) { l.log("WARNING", format, args...) }
