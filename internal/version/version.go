package version

// Version is the service version. Override it at link time:
//
//	-ldflags "-X github.com/Jinvic/ech0-to-next/internal/version.Version=0.2.0"
var Version = "dev"
