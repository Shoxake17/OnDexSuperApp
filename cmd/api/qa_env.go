package main

import "strings"

// splitCSV — vergul bilan ajratilgan ro'yxat (bo'sh elementlarsiz).
func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
