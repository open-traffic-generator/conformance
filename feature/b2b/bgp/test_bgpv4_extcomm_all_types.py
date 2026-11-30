import logging as log
import pytest
from helpers.otg import otg

"""
BGPv4 B2B test: configures one route range per BGP Extended Community
flavour on port 1 and verifies on port 2 (via GetMetrics and GetStates) that
every community is received exactly as configured, both as raw bytes and as
structured fields.
"""

AS_NUMBER = 100

# (name, advertised prefix, config path, field values, expected raw hex)
# The same field names are used by the config and the result (structured) models.
CASES = [
    ("Transitive2OctetAs/RouteTarget", "10.10.1.0",
     ("transitive_2octet_as_type", "route_target_subtype"),
     dict(global_2byte_as=100, local_4byte_admin=100000), "00020064000186a0"),
    ("Transitive2OctetAs/RouteOrigin", "10.10.2.0",
     ("transitive_2octet_as_type", "route_origin_subtype"),
     dict(global_2byte_as=200, local_4byte_admin=200000), "000300c800030d40"),
    ("Transitive4OctetAs/RouteTarget", "10.10.3.0",
     ("transitive_4octet_as_type", "route_target_subtype"),
     dict(global_4byte_as=400000, local_2byte_admin=10000), "020200061a802710"),
    ("Transitive4OctetAs/RouteOrigin", "10.10.4.0",
     ("transitive_4octet_as_type", "route_origin_subtype"),
     dict(global_4byte_as=400001, local_2byte_admin=20000), "020300061a814e20"),
    ("TransitiveIpv4Address/RouteTarget", "10.10.5.0",
     ("transitive_ipv4_address_type", "route_target_subtype"),
     dict(global_ipv4_admin="192.0.2.1", local_2byte_admin=300), "0102c0000201012c"),
    ("TransitiveIpv4Address/RouteOrigin", "10.10.6.0",
     ("transitive_ipv4_address_type", "route_origin_subtype"),
     dict(global_ipv4_admin="192.0.2.2", local_2byte_admin=400), "0103c00002020190"),
    ("TransitiveOpaque/Color", "10.10.7.0",
     ("transitive_opaque_type", "color_subtype"),
     dict(flags=0xABBA, color=0xBADDEED), "030babba0baddeed"),
    ("TransitiveOpaque/Encapsulation", "10.10.8.0",
     ("transitive_opaque_type", "encapsulation_subtype"),
     dict(reserved=0xBAD, tunnel_type=15), "030c00000bad000f"),
    ("NonTransitive2OctetAs/LinkBandwidth", "10.10.9.0",
     ("non_transitive_2octet_as_type", "link_bandwidth_subtype"),
     dict(global_2byte_as=100, bandwidth=10000), "40040064461c4000"),
    ("Transitive2OctetAs/LinkBandwidth", "10.10.10.0",
     ("transitive_2octet_as_type", "link_bandwidth_subtype"),
     dict(global_2byte_as=2222, bandwidth=10000), "000408ae461c4000"),
    # Custom: community type 0x11, subtype 0x22, 6-byte value.
    # The controller returns no structured form for it, raw only.
    ("Custom", "10.10.11.0", None,
     dict(community_type="11", community_subtype="22", value="FFFFFF112233"),
     "1122ffffff112233"),
]


@pytest.mark.all
@pytest.mark.cpdp
def test_bgpv4_extcomm_all_types():
    api = otg.OtgApi()
    c = bgpv4_extcomm_config(api)
    api.set_config(c)
    api.start_protocols()

    try:
        n = len(CASES)
        api.wait_for(
            fn=lambda: bgp_metrics_ok(api, n),
            fn_name="wait_for_bgp_metrics",
            timeout_seconds=60,
        )

        received = {}

        def prefixes_ok():
            received.clear()
            for b in api.get_bgp_prefixes():
                if b.bgp_peer_name != "p2peer1":
                    continue
                for p in b.ipv4_unicast_prefixes:
                    received[p.ipv4_address] = p
            return len(received) >= n

        api.wait_for(
            fn=prefixes_ok, fn_name="wait_for_bgp_prefixes", timeout_seconds=60
        )

        errors = []
        for name, prefix, path, fields, raw in CASES:
            err = check_prefix(received.get(prefix), prefix, path, fields, raw)
            if err:
                errors.append("%s: %s" % (name, err))
            else:
                log.info("PASS %s", name)
        assert not errors, "\n".join(errors)
    finally:
        api.stop_protocols()


def check_prefix(p, prefix, path, fields, raw):
    if p is None:
        return "prefix %s not received on p2peer1" % prefix
    if p.prefix_length != 24:
        return "prefix %s: length %d, want 24" % (prefix, p.prefix_length)
    comms = list(p.extended_communities)
    if len(comms) != 1:
        return "prefix %s: got %d extended communities, want 1" % (prefix, len(comms))
    ec = comms[0]
    if (ec.raw or "").lower() != raw.lower():
        return "prefix %s: raw = %r, want %r" % (prefix, ec.raw, raw)
    if path is None:
        return None
    if ec.structured is None or ec.structured.choice is None:
        return "prefix %s: structured extended community missing" % prefix
    obj = ec.structured
    for attr in path:
        obj = getattr(obj, attr)
    for k, want in fields.items():
        got = getattr(obj, k)
        if got != want:
            return "prefix %s: %s = %r, want %r" % (prefix, k, got, want)
    return None


def bgp_metrics_ok(api, n):
    metrics = {m.name: m for m in api.get_bgpv4_metrics()}
    p1, p2 = metrics.get("p1peer1"), metrics.get("p2peer1")
    if p1 is None or p2 is None:
        return False
    if p1.session_state != p1.UP or p2.session_state != p2.UP:
        return False
    if p1.session_flap_count != 0 or p2.session_flap_count != 0:
        raise Exception(
            "unexpected session flaps p1=%d p2=%d"
            % (p1.session_flap_count, p2.session_flap_count)
        )
    return p1.routes_advertised == n and p2.routes_received == n


def bgpv4_extcomm_config(api):
    c = api.api.config()
    p1 = c.ports.add(name="p1", location=api.test_config.otg_ports[0])
    p2 = c.ports.add(name="p2", location=api.test_config.otg_ports[1])
    c.layer1.add(
        name="ly", port_names=[p1.name, p2.name], speed=api.test_config.otg_speed
    )

    d1 = c.devices.add(name="d1")
    d2 = c.devices.add(name="d2")

    # d1 advertises one route range per extended community
    d1_eth = d1.ethernets.add(name="d1Eth")
    d1_eth.connection.port_name = p1.name
    d1_eth.mac = "00:00:01:01:01:01"
    d1_eth.mtu = 1500
    d1_ip = d1_eth.ipv4_addresses.add(name="p1d1ipv4")
    d1_ip.set(address="1.1.1.1", gateway="1.1.1.2", prefix=24)

    d1.bgp.router_id = "1.1.1.1"
    d1_peer = d1.bgp.ipv4_interfaces.add(ipv4_name=d1_ip.name).peers.add(
        name="p1peer1"
    )
    d1_peer.set(as_number=AS_NUMBER, as_type=d1_peer.IBGP, peer_address="1.1.1.2")

    for i, (_, prefix, path, fields, _) in enumerate(CASES):
        rr = d1_peer.v4_routes.add(name="p1d1peer1rrv4_%d" % (i + 1))
        rr.addresses.add(address=prefix, prefix=24, count=1)
        ec = rr.extended_communities.add()
        if path is None:
            ec.custom.set(**fields)
        else:
            sub = getattr(ec, path[0])
            getattr(sub, path[1]).set(**fields)

    # d2 is the receiver
    d2_eth = d2.ethernets.add(name="d2Eth")
    d2_eth.connection.port_name = p2.name
    d2_eth.mac = "00:00:02:02:02:02"
    d2_eth.mtu = 1500
    d2_ip = d2_eth.ipv4_addresses.add(name="p2d2ipv4")
    d2_ip.set(address="1.1.1.2", gateway="1.1.1.1", prefix=24)

    d2.bgp.router_id = "1.1.1.2"
    d2_peer = d2.bgp.ipv4_interfaces.add(ipv4_name=d2_ip.name).peers.add(
        name="p2peer1"
    )
    d2_peer.set(as_number=AS_NUMBER, as_type=d2_peer.IBGP, peer_address="1.1.1.1")
    d2_peer.learned_information_filter.set(unicast_ipv4_prefix=True)

    return c
