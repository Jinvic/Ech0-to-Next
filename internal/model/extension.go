package model

import "strings"

// MapLegacyExtensionType converts old Ech0 extension type names to Ech0-Next.
func MapLegacyExtensionType(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "MUSIC":
		return "music"
	case "VIDEO":
		return "video"
	case "GITHUBPROJ", "GITHUB_PROJECT":
		return "github_project"
	case "WEBSITE":
		return "website"
	case "LOCATION":
		return "location"
	case "TWEET":
		return "tweet"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func MapNextExtensionType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "music":
		return "MUSIC"
	case "video":
		return "VIDEO"
	case "github_project", "githubproj":
		return "GITHUBPROJ"
	case "website":
		return "WEBSITE"
	case "location":
		return "LOCATION"
	case "tweet":
		return "TWEET"
	default:
		return strings.ToUpper(strings.TrimSpace(raw))
	}
}
