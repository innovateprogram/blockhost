package servers

import (
	"slices"
	"testing"
)

func TestHeapSizes(t *testing.T) {
	cases := []struct{ ram, init, max int }{
		{8192, 1024, 7209},
		{2048, 1024, 1664},
		{1024, 640, 640},
		{512, 512, 512},
		{32768, 1024, 31232},
	}
	for _, c := range cases {
		i, m := heapSizes(c.ram)
		if i != c.init || m != c.max {
			t.Errorf("heapSizes(%d) = %d, %d; want %d, %d", c.ram, i, m, c.init, c.max)
		}
	}
}

func TestJVMArgs(t *testing.T) {
	a := jvmArgs(8192, 21)
	if a[0] != "-Xms1024M" || a[1] != "-Xmx7209M" {
		t.Fatalf("heap args %v", a[:2])
	}
	if slices.Contains(a, "-XX:+AlwaysPreTouch") {
		t.Fatal("AlwaysPreTouch still set")
	}
	if !slices.Contains(a, "-XX:G1PeriodicGCInterval=300000") {
		t.Fatal("no periodic GC on Java 21")
	}
	if slices.Contains(jvmArgs(8192, 8), "-XX:G1PeriodicGCInterval=300000") {
		t.Fatal("periodic GC flag on Java 8")
	}
}
