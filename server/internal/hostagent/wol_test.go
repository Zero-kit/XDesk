package hostagent

import (
	"net"
	"testing"
)

func TestWakeBroadcastFollowsInterfaceSubnet(t *testing.T) {
	for _, tc := range []struct{ cidr, want string }{
		{"192.0.2.36/26", "192.0.2.63"},
		{"198.51.100.145/25", "198.51.100.255"},
		{"192.0.2.12/31", ""},
		{"2001:db8::1/64", ""},
	} {
		ip, subnet, err := net.ParseCIDR(tc.cidr)
		if err != nil {
			t.Fatal(err)
		}
		subnet.IP = ip
		route, valid := broadcastRoute(subnet)
		if valid != (tc.want != "") || valid && (route.broadcast.String() != tc.want || !route.source.Equal(ip)) {
			t.Errorf("route for %s: %+v, valid=%t", tc.cidr, route, valid)
		}
	}
}
