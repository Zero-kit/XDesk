package stream

import "net"

// OutboundIPv4 returns the local address for the default route. A proxy
// adapter may own that route, so fall back to a real interface in that case.
func OutboundIPv4() net.IP {
	// UDP connect only selects a route. It sends no packet.
	if conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(8, 8, 8, 8), Port: 80}); err == nil {
		addr := conn.LocalAddr().(*net.UDPAddr)
		conn.Close()
		if ip := outboundCandidate(addr.IP); ip != nil {
			return ip
		}
	}
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			if network, ok := addr.(*net.IPNet); ok {
				if ip := outboundCandidate(network.IP); ip != nil {
					return ip
				}
			}
		}
	}
	return nil
}

func outboundCandidate(ip net.IP) net.IP {
	v4 := ip.To4()
	if v4 == nil || !v4.IsGlobalUnicast() || IsProxyFakeIP(v4) {
		return nil
	}
	return v4
}
