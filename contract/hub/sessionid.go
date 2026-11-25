package hub

import "strings"

// IsDerivedSessionID reports whether sessionID is an execution-only session
// derived from a root session. The syntax is part of the hub wire identity:
// session.list must hide these rows while the index keeps them for routing.
func IsDerivedSessionID(sessionID string) bool {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return false
	}
	for {
		cut := strings.LastIndexByte(id, '-')
		if cut <= 0 {
			return false
		}
		id = id[:cut]
		if isRootHubSessionID(id) {
			return true
		}
	}
}

func isRootHubSessionID(id string) bool {
	if id == "" {
		return false
	}
	if strings.ContainsRune(id, '_') {
		parts := strings.Split(id, "_")
		if len(parts) < 2 || len(parts) > 3 || !allHubSessionLetters(parts[0]) {
			return false
		}
		for _, part := range parts[1:] {
			if !allHubSessionDigits(part) {
				return false
			}
		}
		return true
	}
	parts := strings.Split(id, "-")
	if len(parts) == 2 && parts[0] == "s" && len(parts[1]) >= 8 && allHubSessionHex(parts[1]) {
		return true
	}
	if len(parts) != 3 || !allHubSessionLetters(parts[0]) {
		return false
	}
	return allHubSessionDigits(parts[1]) && allHubSessionDigits(parts[2])
}

func allHubSessionHex(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if !((character >= '0' && character <= '9') || (character >= 'a' && character <= 'f') || (character >= 'A' && character <= 'F')) {
			return false
		}
	}
	return true
}

func allHubSessionLetters(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < 'a' || character > 'z' {
			return false
		}
	}
	return true
}

func allHubSessionDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}
