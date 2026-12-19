package client

import "testing"

func TestLooksLikeSecret(t *testing.T) {
	yes := []string{"Tr0ub4dor&3", "hunter2!X", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", "25dc7f62-5207-4461-b451-f80ffe63d623",
		"a1b2c3d4e5f6a7b8c9d0e1f2", "P@ssw0rd", "x7#kLm9q"}
	no := []string{"Hallo Welt", "https://example.com/a?b=1", "max@example.com", "Donaudampfschiff", "0151 1234567",
		"C:\\Users\\Martin", "/etc/passwd", "kurz1!", "Neu vom PC", "2026-12-19", "Mittwoch,Donnerstag"}
	for _, s := range yes {
		if !LooksLikeSecret(s) {
			t.Errorf("should be secret: %q", s)
		}
	}
	for _, s := range no {
		if LooksLikeSecret(s) {
			t.Errorf("should not be secret: %q", s)
		}
	}
}
