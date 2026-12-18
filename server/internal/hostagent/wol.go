package hostagent

import (
	"fmt"
	"net"
	"strings"
)

func localMACAddress(lanIP string) string {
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

// sendWakeOnLAN broadcasts a standard 102-byte Magic Packet to UDP ports 9 and 7.
func sendWakeOnLAN(macStr string) error {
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

	var lastErr error
	sent := false
	for _, port := range []int{9, 7} {
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{
			IP:   net.IPv4bcast,
			Port: port,
		})
		if err != nil {
			lastErr = err
			continue
		}
		_, err = conn.Write(pkt)
		_ = conn.Close()
		if err != nil {
			lastErr = err
			continue
		}
		sent = true
	}
	if !sent && lastErr != nil {
		return lastErr
	}
	return nil
}
