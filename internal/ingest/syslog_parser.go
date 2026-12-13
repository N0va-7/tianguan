// Package ingest implements syslog receipt/parsing and dispatch into workflow
// triggers. Parsing is intentionally permissive: unparsable input is never
// dropped merely because a device emits non-standard syslog.
package ingest

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	rfc3164RE  = regexp.MustCompile(`^<(\d+)>([A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+(\S+)\s+([^\s:\[]+)(?:\[([^\]]+)\])?:\s*(.*)$`)
	rfc5424RE  = regexp.MustCompile(`^<(\d+)>1\s+(\S+)\s+(\S+)\s+(\S+)\s+(\S+)\s+(\S+)\s+(.*)$`)
	priorityRE = regexp.MustCompile(`^<(\d+)>`)
)

func ParseSyslog(raw []byte, format string) map[string]any {
	text := strings.TrimRight(string(raw), "\r\n")
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" || format == "auto" {
		if rfc5424RE.MatchString(text) {
			format = "rfc5424"
		} else if rfc3164RE.MatchString(text) {
			format = "rfc3164"
		} else {
			format = "raw"
		}
	}
	out := map[string]any{
		"raw": text, "message": text, "format": format,
		"severity": "info", "syslog_severity_text": "info",
	}
	switch format {
	case "rfc5424":
		parseRFC5424(text, out)
	case "rfc3164":
		parseRFC3164(text, out)
	}
	if match := priorityRE.FindStringSubmatch(text); len(match) == 2 {
		if priority, err := strconv.Atoi(match[1]); err == nil {
			out["syslog_priority"] = priority
			out["syslog_facility"] = priority / 8
			sev := priority % 8
			out["syslog_severity"] = sev
			out["syslog_severity_text"] = syslogSeverityName(sev)
			out["severity"] = platformSeverity(sev)
		}
	}
	return out
}

func parseRFC3164(text string, out map[string]any) {
	match := rfc3164RE.FindStringSubmatch(text)
	if len(match) != 7 {
		return
	}
	out["format"] = "rfc3164"
	out["hostname"] = match[3]
	out["app_name"] = match[4]
	if match[5] != "" {
		out["proc_id"] = match[5]
	}
	out["message"] = match[6]
	if ts, err := time.ParseInLocation("Jan 2 15:04:05", match[2], time.Local); err == nil {
		now := time.Now()
		ts = time.Date(now.Year(), ts.Month(), ts.Day(), ts.Hour(), ts.Minute(), ts.Second(), 0, time.Local)
		out["occurred_at"] = ts.UTC().Format(time.RFC3339)
	} else {
		out["occurred_at"] = match[2]
	}
}

func parseRFC5424(text string, out map[string]any) {
	match := rfc5424RE.FindStringSubmatch(text)
	if len(match) != 8 {
		return
	}
	out["format"] = "rfc5424"
	if match[2] != "-" {
		if ts, err := time.Parse(time.RFC3339Nano, match[2]); err == nil {
			out["occurred_at"] = ts.UTC().Format(time.RFC3339)
		} else {
			out["occurred_at"] = match[2]
		}
	}
	if match[3] != "-" {
		out["hostname"] = match[3]
	}
	if match[4] != "-" {
		out["app_name"] = match[4]
	}
	if match[5] != "-" {
		out["proc_id"] = match[5]
	}
	if match[6] != "-" {
		out["msg_id"] = match[6]
	}
	msg := strings.TrimSpace(match[7])
	// Strip simple structured-data blocks. This intentionally does not attempt
	// to expose SD parameters in M5; the raw field remains authoritative.
	for strings.HasPrefix(msg, "[") {
		end := strings.Index(msg, "]")
		if end < 0 {
			break
		}
		msg = strings.TrimSpace(msg[end+1:])
	}
	if strings.HasPrefix(msg, "-") {
		msg = strings.TrimSpace(strings.TrimPrefix(msg, "-"))
	}
	if msg != "" {
		out["message"] = msg
	} else {
		out["message"] = ""
	}
}

func syslogSeverityName(sev int) string {
	switch sev {
	case 0:
		return "emergency"
	case 1:
		return "alert"
	case 2:
		return "critical"
	case 3:
		return "error"
	case 4:
		return "warning"
	case 5:
		return "notice"
	case 6:
		return "info"
	case 7:
		return "debug"
	default:
		return fmt.Sprintf("severity%d", sev)
	}
}

func platformSeverity(syslogSeverity int) string {
	switch {
	case syslogSeverity <= 2:
		return "critical"
	case syslogSeverity == 3:
		return "high"
	case syslogSeverity == 4:
		return "medium"
	case syslogSeverity == 5:
		return "low"
	default:
		return "info"
	}
}
