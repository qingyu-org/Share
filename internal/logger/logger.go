package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"
)

type Level int

const (
	Debug Level = iota
	Info
	Warn
	Error
)

var current = Info

// Configure sets the global log level from LOG_LEVEL / APP_ENV.
func Configure() {
	name := strings.ToLower(strings.TrimSpace(os.Getenv("LOG_LEVEL")))
	switch name {
	case "debug":
		current = Debug
	case "info":
		current = Info
	case "warning", "warn":
		current = Warn
	case "error", "critical":
		current = Error
	case "":
		if IsProduction() {
			current = Warn
		} else {
			current = Info
		}
	default:
		current = Info
	}
	log.SetFlags(0)
	log.SetOutput(os.Stdout)
}

func IsProduction() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	return env == "production" || env == "prod"
}

func AccessLogEnabled() bool {
	if v, ok := os.LookupEnv("ACCESS_LOG"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		default:
			return false
		}
	}
	return !IsProduction()
}

func write(level Level, label, format string, args ...any) {
	if level < current {
		return
	}
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(os.Stdout, "%s - FileCodeBox - %s - %s\n", time.Now().Format("2006-01-02 15:04:05"), label, msg)
}

func Debugf(format string, args ...any) { write(Debug, "DEBUG", format, args...) }
func Infof(format string, args ...any)  { write(Info, "INFO", format, args...) }
func Warnf(format string, args ...any)  { write(Warn, "WARNING", format, args...) }
func Errorf(format string, args ...any) { write(Error, "ERROR", format, args...) }

// Writer returns an io.Writer for the HTTP server error log.
func Writer() io.Writer { return log.Writer() }
