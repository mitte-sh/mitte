package deployer

import (
	"testing"
)

func TestPickHostPortPrefersWebPort(t *testing.T) {
	ports := map[int]string{
		22:   "32799",
		3000: "32800",
	}

	hostPort, ok := pickHostPort(ports)
	if !ok {
		t.Fatal("expected a port to be picked")
	}
	if hostPort != "32800" {
		t.Errorf("expected web port 3000 (32800) to be preferred, got %s", hostPort)
	}
}

func TestPickHostPortFallsBackToLowest(t *testing.T) {
	ports := map[int]string{
		22:   "32799",
		5432: "32800",
	}

	hostPort, ok := pickHostPort(ports)
	if !ok {
		t.Fatal("expected a port to be picked")
	}
	if hostPort != "32799" {
		t.Errorf("expected lowest port 22 (32799) when no web port present, got %s", hostPort)
	}
}

func TestPickHostPortEmpty(t *testing.T) {
	if _, ok := pickHostPort(map[int]string{}); ok {
		t.Error("expected no port from empty map")
	}
}

func TestIsWebPort(t *testing.T) {
	for _, p := range []int{80, 443, 8000, 8080, 8081, 3000, 4000, 5000, 9000} {
		if !isWebPort(p) {
			t.Errorf("expected %d to be a web port", p)
		}
	}
	if isWebPort(22) {
		t.Error("did not expect 22 to be a web port")
	}
	if isWebPort(5432) {
		t.Error("did not expect 5432 to be a web port")
	}
}
