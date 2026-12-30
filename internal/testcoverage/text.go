package testcoverage

import (
	"bytes"
	"strconv"
	"strings"
)

func number(s string) (int, bool) {
	n, err := strconv.ParseUint(s, 10, 31)
	return int(n), err == nil
}

func positive(s string) (int, bool) {
	n, ok := number(s)
	return n, ok && n > 0
}

func hits(s string) (bool, bool) {
	n, err := strconv.ParseUint(s, 10, 64)
	return n > 0, err == nil
}

func (r *reader) lcov(data []byte) error {
	var file *target
	open, found := false, false
	for row := range bytes.SplitSeq(data, []byte("\n")) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		s := strings.TrimSuffix(string(row), "\r")
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if s == "end_of_record" {
			if !open {
				return errFormat
			}
			open = false
			continue
		}
		key, value, ok := strings.Cut(s, ":")
		if !ok {
			return errFormat
		}
		switch key {
		case "TN":
			if open {
				return errFormat
			}
		case "SF", "KF":
			if open || value == "" {
				return errFormat
			}
			open, found = true, true
			file = r.match(value, nil, "")
		case "DA":
			if !open {
				return errFormat
			}
			line, rest, ok := strings.Cut(value, ",")
			count, checksum, hasChecksum := strings.Cut(rest, ",")
			n, valid := positive(line)
			hit, parsed := hits(count)
			if !ok || !valid || !parsed || hasChecksum && (checksum == "" || len(checksum) > 128 || strings.Contains(checksum, ",")) {
				return errFormat
			}
			if err := r.measure(file, position{start: n, end: n}, measurement{hit: hit, checksum: checksum}); err != nil {
				return err
			}
		case "VER", "FN", "FNL", "FNA", "FNDA", "FNC", "FNF", "FNH", "BRDA", "BRF", "BRH", "MCDC", "MCDCF", "MCDCH", "LF", "LH":
			if !open {
				return errFormat
			}
		default:
			return errFormat
		}
	}
	if !found || open {
		return errFormat
	}
	return nil
}

func coordinate(s string) (int, int, bool) {
	x, y, ok := strings.Cut(s, ".")
	line, a := positive(x)
	column, b := positive(y)
	return line, column, ok && a && b
}

func (r *reader) goProfile(data []byte) error {
	header, body, _ := bytes.Cut(data, []byte("\n"))
	mode := strings.TrimSpace(string(header))
	switch mode {
	case "mode: set", "mode: count", "mode: atomic":
	default:
		return errFormat
	}
	var previous string
	var file *target
	for row := range bytes.SplitSeq(body, []byte("\n")) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		s := strings.TrimSuffix(string(row), "\r")
		if s == "" {
			continue
		}
		colon := strings.LastIndexByte(s, ':')
		if colon <= 0 {
			return errFormat
		}
		name, fields := s[:colon], strings.Fields(s[colon+1:])
		if len(fields) != 3 {
			return errFormat
		}
		from, to, ok := strings.Cut(fields[0], ",")
		start, x, a := coordinate(from)
		end, y, b := coordinate(to)
		stmts, c := number(fields[1])
		hit, d := hits(fields[2])
		// Empty blocks can have identical endpoints, even with a hit count.
		invalidBounds := end < start || end == start && (y < x || y == x && stmts != 0)
		if !ok || !a || !b || !c || !d || invalidBounds ||
			mode == "mode: set" && fields[2] != "0" && fields[2] != "1" {
			return errFormat
		}
		if name != previous {
			file = r.match(name, nil, "")
			previous = name
		}
		if stmts == 0 {
			continue
		}
		if err := r.measure(file, position{start, end, x, y}, measurement{hit: hit, statements: stmts}); err != nil {
			return err
		}
	}
	if previous == "" {
		return errFormat
	}
	return nil
}
