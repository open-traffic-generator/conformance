//go:build all || cpdp

package bgp

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/open-traffic-generator/snappi/gosnappi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Standalone BGPv4 B2B test: configures one route range per BGP Extended
// Community flavour on port1 and verifies on port2 that every community is
// received exactly as configured, using
//   - GetMetrics (bgpv4)        -> session state / routes advertised & received
//   - GetStates  (bgp_prefixes) -> raw + structured extended community fields
//
// It deliberately does not use the shared helpers; only gosnappi and grpc.
//
// Overridable via environment:
//
//	EXTCOMM_TRANSPORT      grpc | http                    (default grpc)
//	EXTCOMM_GRPC_SERVER    controller gRPC address        (default 127.0.0.1:40051)
//	EXTCOMM_HTTP_SERVER    controller HTTP(S) location    (default https://127.0.0.1:8443)
//	EXTCOMM_PORT1          port1 location                 (default veth-a)
//	EXTCOMM_PORT2          port2 location                 (default veth-z)
const (
	ecDefaultGrpcServer = "127.0.0.1:40051"
	ecDefaultHttpServer = "https://127.0.0.1:8443"
	ecDefaultPort1      = "veth-a"
	ecDefaultPort2      = "veth-z"
	ecAsNumber          = 100
	ecPollTimeout       = 60 * time.Second
	ecPollInterval      = 1 * time.Second
	ecGrpcTimeout       = 120 * time.Second
)

func ecEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// ecNewApi builds a gosnappi API handle over gRPC (default) or HTTP.
func ecNewApi() (gosnappi.Api, func(), error) {
	api := gosnappi.NewApi()
	api.SetVersionCompatibilityCheck(false)
	switch ecEnv("EXTCOMM_TRANSPORT", "grpc") {
	case "http":
		api.NewHttpTransport().
			SetVerify(false).
			SetLocation(ecEnv("EXTCOMM_HTTP_SERVER", ecDefaultHttpServer))
		return api, func() {}, nil
	case "grpc":
		addr := ecEnv("EXTCOMM_GRPC_SERVER", ecDefaultGrpcServer)
		ctx, cancel := context.WithTimeout(context.Background(), ecGrpcTimeout)
		defer cancel()
		conn, err := grpc.DialContext(ctx, addr,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(1024*1024*100)),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("dial gRPC %s: %w", addr, err)
		}
		api.NewGrpcTransport().
			SetRequestTimeout(ecGrpcTimeout).
			SetClientConnection(conn).
			SetLocation(addr)
		return api, func() { conn.Close() }, nil
	}
	return nil, nil, fmt.Errorf("EXTCOMM_TRANSPORT must be grpc or http")
}

// ecCase describes one route range carrying one extended community.
type ecCase struct {
	name      string
	prefix    string // advertised /24 network
	configure func(c gosnappi.BgpExtendedCommunity)
	rawHex    string // expected wire bytes (8 octets) as hex
	// verify checks the structured view; nil when the controller does not
	// return a structured form (custom type).
	verify func(r gosnappi.ResultExtendedCommunity) error
}

func ecCases() []ecCase {
	return []ecCase{
		{
			name: "Transitive2OctetAs/RouteTarget", prefix: "10.10.1.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.Transitive2OctetAsType().RouteTargetSubtype().
					SetGlobal2ByteAs(100).SetLocal4ByteAdmin(100000)
			},
			rawHex: "00020064000186a0",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitive2OctetAsType() || !s.Transitive2OctetAsType().HasRouteTargetSubtype() {
					return fmt.Errorf("structured Transitive2OctetAs/RouteTarget missing")
				}
				v := s.Transitive2OctetAsType().RouteTargetSubtype()
				if v.Global2ByteAs() != 100 || v.Local4ByteAdmin() != 100000 {
					return fmt.Errorf("got global2ByteAs=%d local4ByteAdmin=%d, want 100/100000", v.Global2ByteAs(), v.Local4ByteAdmin())
				}
				return nil
			},
		},
		{
			name: "Transitive2OctetAs/RouteOrigin", prefix: "10.10.2.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.Transitive2OctetAsType().RouteOriginSubtype().
					SetGlobal2ByteAs(200).SetLocal4ByteAdmin(200000)
			},
			rawHex: "000300c800030d40",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitive2OctetAsType() || !s.Transitive2OctetAsType().HasRouteOriginSubtype() {
					return fmt.Errorf("structured Transitive2OctetAs/RouteOrigin missing")
				}
				v := s.Transitive2OctetAsType().RouteOriginSubtype()
				if v.Global2ByteAs() != 200 || v.Local4ByteAdmin() != 200000 {
					return fmt.Errorf("got global2ByteAs=%d local4ByteAdmin=%d, want 200/200000", v.Global2ByteAs(), v.Local4ByteAdmin())
				}
				return nil
			},
		},
		{
			name: "Transitive4OctetAs/RouteTarget", prefix: "10.10.3.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.Transitive4OctetAsType().RouteTargetSubtype().
					SetGlobal4ByteAs(400000).SetLocal2ByteAdmin(10000)
			},
			rawHex: "020200061a802710",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitive4OctetAsType() || !s.Transitive4OctetAsType().HasRouteTargetSubtype() {
					return fmt.Errorf("structured Transitive4OctetAs/RouteTarget missing")
				}
				v := s.Transitive4OctetAsType().RouteTargetSubtype()
				if v.Global4ByteAs() != 400000 || v.Local2ByteAdmin() != 10000 {
					return fmt.Errorf("got global4ByteAs=%d local2ByteAdmin=%d, want 400000/10000", v.Global4ByteAs(), v.Local2ByteAdmin())
				}
				return nil
			},
		},
		{
			name: "Transitive4OctetAs/RouteOrigin", prefix: "10.10.4.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.Transitive4OctetAsType().RouteOriginSubtype().
					SetGlobal4ByteAs(400001).SetLocal2ByteAdmin(20000)
			},
			rawHex: "020300061a814e20",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitive4OctetAsType() || !s.Transitive4OctetAsType().HasRouteOriginSubtype() {
					return fmt.Errorf("structured Transitive4OctetAs/RouteOrigin missing")
				}
				v := s.Transitive4OctetAsType().RouteOriginSubtype()
				if v.Global4ByteAs() != 400001 || v.Local2ByteAdmin() != 20000 {
					return fmt.Errorf("got global4ByteAs=%d local2ByteAdmin=%d, want 400001/20000", v.Global4ByteAs(), v.Local2ByteAdmin())
				}
				return nil
			},
		},
		{
			name: "TransitiveIpv4Address/RouteTarget", prefix: "10.10.5.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.TransitiveIpv4AddressType().RouteTargetSubtype().
					SetGlobalIpv4Admin("192.0.2.1").SetLocal2ByteAdmin(300)
			},
			rawHex: "0102c0000201012c",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitiveIpv4AddressType() || !s.TransitiveIpv4AddressType().HasRouteTargetSubtype() {
					return fmt.Errorf("structured TransitiveIpv4Address/RouteTarget missing")
				}
				v := s.TransitiveIpv4AddressType().RouteTargetSubtype()
				if v.GlobalIpv4Admin() != "192.0.2.1" || v.Local2ByteAdmin() != 300 {
					return fmt.Errorf("got globalIpv4Admin=%s local2ByteAdmin=%d, want 192.0.2.1/300", v.GlobalIpv4Admin(), v.Local2ByteAdmin())
				}
				return nil
			},
		},
		{
			name: "TransitiveIpv4Address/RouteOrigin", prefix: "10.10.6.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.TransitiveIpv4AddressType().RouteOriginSubtype().
					SetGlobalIpv4Admin("192.0.2.2").SetLocal2ByteAdmin(400)
			},
			rawHex: "0103c00002020190",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitiveIpv4AddressType() || !s.TransitiveIpv4AddressType().HasRouteOriginSubtype() {
					return fmt.Errorf("structured TransitiveIpv4Address/RouteOrigin missing")
				}
				v := s.TransitiveIpv4AddressType().RouteOriginSubtype()
				if v.GlobalIpv4Admin() != "192.0.2.2" || v.Local2ByteAdmin() != 400 {
					return fmt.Errorf("got globalIpv4Admin=%s local2ByteAdmin=%d, want 192.0.2.2/400", v.GlobalIpv4Admin(), v.Local2ByteAdmin())
				}
				return nil
			},
		},
		{
			name: "TransitiveOpaque/Color", prefix: "10.10.7.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.TransitiveOpaqueType().ColorSubtype().
					SetFlags(0xabba).SetColor(0xbaddeed)
			},
			rawHex: "030babba0baddeed",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitiveOpaqueType() || !s.TransitiveOpaqueType().HasColorSubtype() {
					return fmt.Errorf("structured TransitiveOpaque/Color missing")
				}
				v := s.TransitiveOpaqueType().ColorSubtype()
				if v.Flags() != 0xabba || v.Color() != 0xbaddeed {
					return fmt.Errorf("got flags=0x%x color=0x%x, want 0xabba/0xbaddeed", v.Flags(), v.Color())
				}
				return nil
			},
		},
		{
			name: "TransitiveOpaque/Encapsulation", prefix: "10.10.8.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.TransitiveOpaqueType().EncapsulationSubtype().
					SetReserved(0xbad).SetTunnelType(15)
			},
			rawHex: "030c00000bad000f",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitiveOpaqueType() || !s.TransitiveOpaqueType().HasEncapsulationSubtype() {
					return fmt.Errorf("structured TransitiveOpaque/Encapsulation missing")
				}
				v := s.TransitiveOpaqueType().EncapsulationSubtype()
				if v.Reserved() != 0xbad || v.TunnelType() != 15 {
					return fmt.Errorf("got reserved=0x%x tunnelType=%d, want 0xbad/15", v.Reserved(), v.TunnelType())
				}
				return nil
			},
		},
		{
			name: "NonTransitive2OctetAs/LinkBandwidth", prefix: "10.10.9.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.NonTransitive2OctetAsType().LinkBandwidthSubtype().
					SetGlobal2ByteAs(100).SetBandwidth(10000)
			},
			rawHex: "40040064461c4000",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasNonTransitive2OctetAsType() || !s.NonTransitive2OctetAsType().HasLinkBandwidthSubtype() {
					return fmt.Errorf("structured NonTransitive2OctetAs/LinkBandwidth missing")
				}
				v := s.NonTransitive2OctetAsType().LinkBandwidthSubtype()
				if v.Global2ByteAs() != 100 || v.Bandwidth() != 10000.0 {
					return fmt.Errorf("got global2ByteAs=%d bandwidth=%v, want 100/10000", v.Global2ByteAs(), v.Bandwidth())
				}
				return nil
			},
		},
		{
			name: "Transitive2OctetAs/LinkBandwidth", prefix: "10.10.10.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.Transitive2OctetAsType().LinkBandwidthSubtype().
					SetGlobal2ByteAs(2222).SetBandwidth(10000)
			},
			rawHex: "000408ae461c4000",
			verify: func(r gosnappi.ResultExtendedCommunity) error {
				s := r.Structured()
				if !s.HasTransitive2OctetAsType() || !s.Transitive2OctetAsType().HasLinkBandwidthSubtype() {
					return fmt.Errorf("structured Transitive2OctetAs/LinkBandwidth missing")
				}
				v := s.Transitive2OctetAsType().LinkBandwidthSubtype()
				if v.Global2ByteAs() != 2222 || v.Bandwidth() != 10000.0 {
					return fmt.Errorf("got global2ByteAs=%d bandwidth=%v, want 2222/10000", v.Global2ByteAs(), v.Bandwidth())
				}
				return nil
			},
		},
		{
			// Custom: community type 0x11, subtype 0x22, 6-byte value.
			name: "Custom", prefix: "10.10.11.0",
			configure: func(c gosnappi.BgpExtendedCommunity) {
				c.Custom().SetCommunityType("11").SetCommunitySubtype("22").SetValue("FFFFFF112233")
			},
			rawHex: "1122ffffff112233",
			verify: nil,
		},
	}
}

func TestBgpv4ExtCommAllTypesB2B(t *testing.T) {
	cases := ecCases()

	api, closeApi, err := ecNewApi()
	if err != nil {
		t.Fatal(err)
	}
	defer closeApi()

	config := ecConfig(cases,
		ecEnv("EXTCOMM_PORT1", ecDefaultPort1),
		ecEnv("EXTCOMM_PORT2", ecDefaultPort2))

	if j, err := config.Marshal().ToJson(); err != nil {
		t.Fatal(err)
	} else {
		t.Log("Configuration: ", j)
	}

	if _, err := api.SetConfig(config); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}

	// always stop protocols on exit
	defer func() {
		cs := gosnappi.NewControlState()
		cs.Protocol().All().SetState(gosnappi.StateProtocolAllState.STOP)
		if _, err := api.SetControlState(cs); err != nil {
			t.Logf("StopProtocol: %v", err)
		}
	}()

	cs := gosnappi.NewControlState()
	cs.Protocol().All().SetState(gosnappi.StateProtocolAllState.START)
	if _, err := api.SetControlState(cs); err != nil {
		t.Fatalf("StartProtocol: %v", err)
	}

	// 1. GetMetrics: session up and all routes advertised / received
	nRoutes := uint64(len(cases))
	err = ecWaitFor(t, "bgpv4 metrics", func() (bool, error) {
		req := gosnappi.NewMetricsRequest()
		req.Bgpv4().SetPeerNames([]string{"p1peer1", "p2peer1"})
		res, err := api.GetMetrics(req)
		if err != nil {
			return false, err
		}
		t.Log(res)
		got := map[string]gosnappi.Bgpv4Metric{}
		for _, m := range res.Bgpv4Metrics().Items() {
			got[m.Name()] = m
		}
		p1, ok1 := got["p1peer1"]
		p2, ok2 := got["p2peer1"]
		if !ok1 || !ok2 {
			return false, nil
		}
		if p1.SessionState() != gosnappi.Bgpv4MetricSessionState.UP ||
			p2.SessionState() != gosnappi.Bgpv4MetricSessionState.UP {
			return false, nil
		}
		if p1.SessionFlapCount() != 0 || p2.SessionFlapCount() != 0 {
			return false, fmt.Errorf("unexpected session flaps p1=%d p2=%d", p1.SessionFlapCount(), p2.SessionFlapCount())
		}
		return p1.RoutesAdvertised() == nRoutes && p2.RoutesReceived() == nRoutes, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. GetStates: every extended community on the receiver must match
	var last gosnappi.StatesResponse
	err = ecWaitFor(t, "bgp prefixes", func() (bool, error) {
		req := gosnappi.NewStatesRequest()
		req.BgpPrefixes().SetBgpPeerNames([]string{"p2peer1"})
		res, err := api.GetStates(req)
		if err != nil {
			return false, err
		}
		last = res
		n := 0
		for _, p := range res.BgpPrefixes().Items() {
			n += len(p.Ipv4UnicastPrefixes().Items())
		}
		return n >= len(cases), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(last)

	if len(last.BgpPrefixes().Items()) != 1 {
		t.Fatalf("expected states for exactly 1 peer, got %d", len(last.BgpPrefixes().Items()))
	}
	received := map[string]gosnappi.BgpPrefixIpv4UnicastState{}
	for _, p := range last.BgpPrefixes().Items()[0].Ipv4UnicastPrefixes().Items() {
		received[p.Ipv4Address()] = p
	}

	for _, tc := range cases {
		tc := tc
		t.Run("GetStates/"+tc.name, func(t *testing.T) {
			p, ok := received[tc.prefix]
			if !ok {
				t.Fatalf("prefix %s not received on p2peer1", tc.prefix)
			}
			if p.PrefixLength() != 24 {
				t.Errorf("prefix %s: length %d, want 24", tc.prefix, p.PrefixLength())
			}
			ecCheckComms(t, tc, p.ExtendedCommunities().Items())
		})
	}
}

// ecCheckComms asserts a prefix carries exactly one community matching tc.
func ecCheckComms(t *testing.T, tc ecCase, comms []gosnappi.ResultExtendedCommunity) {
	t.Helper()
	if len(comms) != 1 {
		t.Fatalf("prefix %s: got %d extended communities, want 1", tc.prefix, len(comms))
	}
	c := comms[0]
	if !strings.EqualFold(c.Raw(), tc.rawHex) {
		t.Errorf("prefix %s: raw = %q, want %q", tc.prefix, c.Raw(), tc.rawHex)
	}
	if tc.verify == nil {
		return
	}
	if !c.HasStructured() {
		t.Fatalf("prefix %s: structured extended community missing", tc.prefix)
	}
	if err := tc.verify(c); err != nil {
		t.Errorf("prefix %s: %v", tc.prefix, err)
	}
}

// ecWaitFor polls fn every ecPollInterval until it returns true, returns an
// error, or ecPollTimeout elapses.
func ecWaitFor(t *testing.T, what string, fn func() (bool, error)) error {
	deadline := time.Now().Add(ecPollTimeout)
	for {
		ok, err := fn()
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: expectation not met within %s", what, ecPollTimeout)
		}
		time.Sleep(ecPollInterval)
	}
}

func ecConfig(cases []ecCase, port1, port2 string) gosnappi.Config {
	config := gosnappi.NewConfig()

	p1 := config.Ports().Add().SetName("p1").SetLocation(port1)
	p2 := config.Ports().Add().SetName("p2").SetLocation(port2)

	d1 := config.Devices().Add().SetName("d1")
	d2 := config.Devices().Add().SetName("d2")

	// ---- device d1 : advertises one route range per extended community ----
	d1Eth := d1.Ethernets().Add().
		SetName("d1Eth").
		SetMac("00:00:01:01:01:01").
		SetMtu(1500)
	d1Eth.Connection().SetPortName(p1.Name())
	d1Eth.Ipv4Addresses().Add().
		SetName("p1d1ipv4").
		SetAddress("1.1.1.1").
		SetGateway("1.1.1.2").
		SetPrefix(24)

	d1Peer := d1.Bgp().
		SetRouterId("1.1.1.1").
		Ipv4Interfaces().Add().
		SetIpv4Name("p1d1ipv4").
		Peers().Add().
		SetName("p1peer1").
		SetPeerAddress("1.1.1.2").
		SetAsNumber(ecAsNumber).
		SetAsType(gosnappi.BgpV4PeerAsType.IBGP)

	for i, tc := range cases {
		rr := d1Peer.V4Routes().Add().SetName(fmt.Sprintf("p1d1peer1rrv4_%d", i+1))
		rr.Addresses().Add().
			SetAddress(tc.prefix).
			SetPrefix(24).
			SetCount(1)
		tc.configure(rr.ExtendedCommunities().Add())
	}

	// ---- device d2 : receiver ----
	d2Eth := d2.Ethernets().Add().
		SetName("d2Eth").
		SetMac("00:00:02:02:02:02").
		SetMtu(1500)
	d2Eth.Connection().SetPortName(p2.Name())
	d2Eth.Ipv4Addresses().Add().
		SetName("p2d2ipv4").
		SetAddress("1.1.1.2").
		SetGateway("1.1.1.1").
		SetPrefix(24)

	d2Peer := d2.Bgp().
		SetRouterId("1.1.1.2").
		Ipv4Interfaces().Add().
		SetIpv4Name("p2d2ipv4").
		Peers().Add().
		SetName("p2peer1").
		SetPeerAddress("1.1.1.1").
		SetAsNumber(ecAsNumber).
		SetAsType(gosnappi.BgpV4PeerAsType.IBGP)
	d2Peer.LearnedInformationFilter().SetUnicastIpv4Prefix(true)

	return config
}
