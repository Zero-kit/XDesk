package hostnet

import (
	"fmt"
	"net"
	"strings"

	"xdesk/server/internal/stream"
)

func LocalMACAddress(lanIP string) string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	fallback := ""
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		mac := strings.TrimSpace(iface.HardwareAddr.String())
		if len(iface.HardwareAddr) != 6 || mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		if lanIP != "" {
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.String() == lanIP {
					return strings.ToUpper(mac)
				}
			}
		}
		if fallback == "" {
			fallback = strings.ToUpper(mac)
		}
	}
	return fallback
}

// SendWakeOnLAN broadcasts a standard 102-byte Magic Packet to UDP ports 9 and 7.
func SendWakeOnLAN(macStr string) error {
	hw, err := net.ParseMAC(strings.TrimSpace(macStr))
	if err != nil || len(hw) != 6 {
		return fmt.Errorf("invalid MAC address: %q", macStr)
	}
	pkt := make([]byte, 6+16*6)
	for i := 0; i < 6; i++ {
		pkt[i] = 0xFF
	}
	for i := 0; i < 16; i++ {
		copy(pkt[6+i*6:], hw)
	}

	var routes []wolRoute
	if interfaces, err := net.Interfaces(); err == nil {
		for _, iface := range interfaces {
			if iface.Flags&(net.FlagUp|net.FlagBroadcast) != net.FlagUp|net.FlagBroadcast || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, addr := range addrs {
				if ipNet, ok := addr.(*net.IPNet); ok {
					if route, valid := broadcastRoute(ipNet); valid {
						routes = append(routes, route)
					}
				}
			}
		}
	}
	routes = append(routes, wolRoute{broadcast: net.IPv4bcast})
	var lastErr error
	sent := false
	for _, route := range routes {
		for _, port := range []int{9, 7} {
			var source *net.UDPAddr
			if route.source != nil {
				source = &net.UDPAddr{IP: route.source}
			}
			conn, err := net.DialUDP("udp4", source, &net.UDPAddr{IP: route.broadcast, Port: port})
			if err == nil {
				_, err = conn.Write(pkt)
				_ = conn.Close()
			}
			if err != nil {
				lastErr = err
			} else {
				sent = true
			}
		}
	}
	if !sent && lastErr != nil {
		return lastErr
	}
	return nil
}

type wolRoute struct {
	source    net.IP
	broadcast net.IP
}

func broadcastRoute(network *net.IPNet) (wolRoute, bool) {
	ip := network.IP.To4()
	ones, bits := network.Mask.Size()
	if ip == nil || bits != 32 || ones == 0 || ones >= 31 {
		return wolRoute{}, false
	}
	broadcast := make(net.IP, net.IPv4len)
	for i := range broadcast {
		broadcast[i] = ip[i] | ^network.Mask[i]
	}
	return wolRoute{source: ip, broadcast: broadcast}, true
}

func LocalLANIP() string {
	if ip := stream.OutboundIPv4(); ip != nil {
		return ip.String()
	}
	return ""
}
