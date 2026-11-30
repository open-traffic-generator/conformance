// Standalone example: advertise BGP routes carrying Extended Communities
// (model: device/bgp/bgpextendedcommunity.yaml, field BgpV4RouteRange.extended_communities)
// from a transmitting OTG BGP peer and verify the receiving peer learns them
// (model: result/bgpprefix.yaml, Result.ExtendedCommunity.raw).
//
// Topology (back-to-back, same as feature/b2b/bgp/ebgp_route_prefix_test.go):
//
//	ptx[dtx, AS1111] <------> prx[drx, AS1112]
//
// Usage:
//
//	OTG_HOST=https://localhost:8443 OTG_PORTS=localhost:5555,localhost:5556 OTG_SPEED=speed_1_gbps \
//	  go run ./examples/bgp_extended_community
package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/open-traffic-generator/snappi/gosnappi"
)

const (
	txIp, txGw, txAs = "1.1.1.1", "1.1.1.2", uint32(1111)
	rxIp, rxGw, rxAs = "1.1.1.2", "1.1.1.1", uint32(1112)
	txNextHop        = "1.1.1.3"
	txAdvRoute       = "10.10.10.1"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func buildConfig(ports []string, speed string) gosnappi.Config {
	c := gosnappi.NewConfig()

	ptx := c.Ports().Add().SetName("ptx").SetLocation(ports[0])
	prx := c.Ports().Add().SetName("prx").SetLocation(ports[1])

	c.Layer1().Add().
		SetName("ly").
		SetPortNames([]string{ptx.Name(), prx.Name()}).
		SetSpeed(gosnappi.Layer1SpeedEnum(speed))

	dtx := c.Devices().Add().SetName("dtx")
	drx := c.Devices().Add().SetName("drx")

	dtxEth := dtx.Ethernets().Add().SetName("dtxEth").SetMac("00:00:01:01:01:01").SetMtu(1500)
	dtxEth.Connection().SetPortName(ptx.Name())
	dtxIpv4 := dtxEth.Ipv4Addresses().Add().SetName("dtxIp").
		SetAddress(txIp).SetGateway(txGw).SetPrefix(24)

	drxEth := drx.Ethernets().Add().SetName("drxEth").SetMac("00:00:01:01:01:02").SetMtu(1500)
	drxEth.Connection().SetPortName(prx.Name())
	drxIpv4 := drxEth.Ipv4Addresses().Add().SetName("drxIp").
		SetAddress(rxIp).SetGateway(rxGw).SetPrefix(24)

	// ---- Transmitting BGP peer, advertising a route with Extended Communities ----
	dtxPeer := dtx.Bgp().SetRouterId(txIp).
		Ipv4Interfaces().Add().SetIpv4Name(dtxIpv4.Name()).
		Peers().Add().
		SetName("dtxBgpv4Peer").
		SetAsNumber(txAs).
		SetAsType(gosnappi.BgpV4PeerAsType.EBGP).
		SetPeerAddress(txGw)

	rr := dtxPeer.V4Routes().Add().
		SetName("dtxBgpv4PeerRrV4").
		SetNextHopIpv4Address(txNextHop).
		SetNextHopAddressType(gosnappi.BgpV4RouteRangeNextHopAddressType.IPV4).
		SetNextHopMode(gosnappi.BgpV4RouteRangeNextHopMode.MANUAL)
	rr.Addresses().Add().SetAddress(txAdvRoute).SetPrefix(32).SetCount(1).SetStep(1)

	// 1. Transitive 2-octet AS: Route Target (type 0x00, subtype 0x02) -> 0002:0064:00000001
	ec := rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.TRANSITIVE_2OCTET_AS_TYPE)
	ec.Transitive2OctetAsType().
		SetChoice(gosnappi.BgpExtendedCommunityTransitive2OctetAsTypeChoice.ROUTE_TARGET_SUBTYPE)
	ec.Transitive2OctetAsType().RouteTargetSubtype().
		SetGlobal2ByteAs(100).
		SetLocal4ByteAdmin(1)

	// 2. Transitive IPv4-address: Route Origin (type 0x01, subtype 0x03)
	ec = rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.TRANSITIVE_IPV4_ADDRESS_TYPE)
	ec.TransitiveIpv4AddressType().
		SetChoice(gosnappi.BgpExtendedCommunityTransitiveIpv4AddressTypeChoice.ROUTE_ORIGIN_SUBTYPE)
	ec.TransitiveIpv4AddressType().RouteOriginSubtype().
		SetGlobalIpv4Admin("2.2.2.2").
		SetLocal2ByteAdmin(7)

	// 3. Transitive 4-octet AS: Route Target (type 0x02, subtype 0x02)
	ec = rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.TRANSITIVE_4OCTET_AS_TYPE)
	ec.Transitive4OctetAsType().
		SetChoice(gosnappi.BgpExtendedCommunityTransitive4OctetAsTypeChoice.ROUTE_TARGET_SUBTYPE)
	ec.Transitive4OctetAsType().RouteTargetSubtype().
		SetGlobal4ByteAs(70000).
		SetLocal2ByteAdmin(5)

	// 4. Transitive Opaque: Color (type 0x03, subtype 0x0b)
	ec = rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.TRANSITIVE_OPAQUE_TYPE)
	ec.TransitiveOpaqueType().
		SetChoice(gosnappi.BgpExtendedCommunityTransitiveOpaqueTypeChoice.COLOR_SUBTYPE)
	ec.TransitiveOpaqueType().ColorSubtype().SetFlags(0).SetColor(200)

	// 5. Transitive Opaque: Encapsulation, tunnel type 8 = VXLAN (type 0x03, subtype 0x0c)
	ec = rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.TRANSITIVE_OPAQUE_TYPE)
	ec.TransitiveOpaqueType().
		SetChoice(gosnappi.BgpExtendedCommunityTransitiveOpaqueTypeChoice.ENCAPSULATION_SUBTYPE)
	ec.TransitiveOpaqueType().EncapsulationSubtype().SetReserved(0).SetTunnelType(8)

	// 6. Non-transitive 2-octet AS: Link Bandwidth (type 0x40, subtype 0x04)
	ec = rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.NON_TRANSITIVE_2OCTET_AS_TYPE)
	ec.NonTransitive2OctetAsType().
		SetChoice(gosnappi.BgpExtendedCommunityNonTransitive2OctetAsTypeChoice.LINK_BANDWIDTH_SUBTYPE)
	ec.NonTransitive2OctetAsType().LinkBandwidthSubtype().
		SetGlobal2ByteAs(100).
		SetBandwidth(125000000) // bytes/sec == 1 Gbps

	// 7. Custom: raw type/subtype/value
	ec = rr.ExtendedCommunities().Add()
	ec.SetChoice(gosnappi.BgpExtendedCommunityChoice.CUSTOM)
	ec.Custom().SetCommunityType("80").SetCommunitySubtype("01").SetValue("0a0b0c0d0e0f")

	// ---- Receiving BGP peer, with learned-info filter so prefixes are retrievable ----
	drxPeer := drx.Bgp().SetRouterId(rxIp).
		Ipv4Interfaces().Add().SetIpv4Name(drxIpv4.Name()).
		Peers().Add().
		SetName("drxBgpv4Peer").
		SetAsNumber(rxAs).
		SetAsType(gosnappi.BgpV4PeerAsType.EBGP).
		SetPeerAddress(rxGw)
	drxPeer.LearnedInformationFilter().SetUnicastIpv4Prefix(true)

	return c
}

func waitFor(name string, fn func() bool) {
	for i := 0; i < 60; i++ {
		if fn() {
			log.Printf("%s: OK", name)
			return
		}
		time.Sleep(time.Second)
	}
	log.Fatalf("%s: timed out", name)
}

func main() {
	host := env("OTG_HOST", "https://localhost:8443")
	ports := strings.Split(env("OTG_PORTS", "localhost:5555,localhost:5556"), ",")
	speed := env("OTG_SPEED", "speed_1_gbps")

	api := gosnappi.NewApi()
	api.SetVersionCompatibilityCheck(true)
	api.NewHttpTransport().SetLocation(host).SetVerify(false)

	cfg := buildConfig(ports, speed)
	fmt.Println(cfg.ToYaml())

	if _, err := api.SetConfig(cfg); err != nil {
		log.Fatal(err)
	}
	cs := gosnappi.NewControlState()
	cs.Protocol().All().SetState(gosnappi.StateProtocolAllState.START)
	if _, err := api.SetControlState(cs); err != nil {
		log.Fatal(err)
	}

	waitFor("bgp sessions up", func() bool {
		req := gosnappi.NewMetricsRequest()
		req.Bgpv4()
		res, err := api.GetMetrics(req)
		if err != nil || len(res.Bgpv4Metrics().Items()) == 0 {
			return false
		}
		for _, m := range res.Bgpv4Metrics().Items() {
			if m.SessionState() != gosnappi.Bgpv4MetricSessionState.UP {
				return false
			}
		}
		return true
	})

	var got []string
	waitFor("route with extended communities received", func() bool {
		req := gosnappi.NewStatesRequest()
		req.BgpPrefixes().SetBgpPeerNames([]string{"drxBgpv4Peer"})
		res, err := api.GetStates(req)
		if err != nil {
			return false
		}
		for _, st := range res.BgpPrefixes().Items() {
			for _, p := range st.Ipv4UnicastPrefixes().Items() {
				if p.Ipv4Address() == txAdvRoute {
					got = got[:0]
					for _, e := range p.ExtendedCommunities().Items() {
						got = append(got, strings.ToLower(e.Raw()))
					}
					return len(got) == len(cfg.Devices().Items()[0].Bgp().Ipv4Interfaces().Items()[0].
						Peers().Items()[0].V4Routes().Items()[0].ExtendedCommunities().Items())
				}
			}
		}
		return false
	})

	fmt.Printf("Received extended communities for %s:\n", txAdvRoute)
	for _, g := range got {
		fmt.Println("  ", g)
	}

	// Verify the deterministic encodings (bandwidth float/custom checked by prefix only).
	want := []string{
		"0002006400000001", // RT 2-octet AS 100:1
		"0103020202020007", // RO IPv4 2.2.2.2:7
		"0202000111700005", // RT 4-octet AS 70000:5
		"030b0000000000c8", // Color 200
		"030c000000000008", // Encapsulation VXLAN
		"8001" + "0a0b0c0d0e0f",
	}
	failed := false
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
			}
		}
		if !found {
			failed = true
			fmt.Println("MISSING:", w)
		}
	}
	// Non-transitive link bandwidth: 0x4004 + AS 0x0064 + IEEE754 float
	lbOk := false
	for _, g := range got {
		if strings.HasPrefix(g, "40040064") {
			lbOk = true
		}
	}
	if !lbOk {
		failed = true
		fmt.Println("MISSING: non-transitive link bandwidth (40040064...)")
	}
	if failed {
		os.Exit(1)
	}
	fmt.Println("PASS: all extended communities received as advertised")

	// Cleanup, as conformance tests do.
	api.SetConfig(gosnappi.NewConfig())
}
