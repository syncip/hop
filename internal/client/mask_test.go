package client

import "testing"

func TestMaskAndContains(t *testing.T) {
	k := "25dc7f62-5207-4461-b451-f80ffe63d623"
	if m := MaskKey(k); m != "25dc••••-••••-••••-••••-••••d623" {
		t.Fatal(m)
	}
	if !ContainsKey("key: 25DC7F62-5207-4461-B451-F80FFE63D623", k) || ContainsKey("hello", k) || ContainsKey("x", "") {
		t.Fatal("ContainsKey")
	}
	if PairLink("https://a.b", k) != "wurmloch://pair?server=https%3A%2F%2Fa.b&key="+k {
		t.Fatal(PairLink("https://a.b", k))
	}
}
