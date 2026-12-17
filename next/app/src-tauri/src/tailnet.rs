//! https://www.rfc-editor.org/rfc/rfc6598
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};
use std::sync::Mutex;
use std::time::{Duration, Instant};

pub fn in_range(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            let o = v4.octets();
            o[0] == 100 && o[1] & 0xc0 == 64
        }
        IpAddr::V6(v6) => v6.segments()[..3] == [0xfd7a, 0x115c, 0xa1e0],
    }
}

const FRESH: Duration = Duration::from_secs(1);

static PEERS: Cached = Mutex::new(None);

#[derive(Default)]
pub struct Reading {
    locals: Vec<IpAddr>,
    peers: Vec<IpAddr>,
}

impl Reading {
    #[cfg(test)]
    pub fn of(locals: Vec<IpAddr>, peers: Vec<IpAddr>) -> Reading {
        Reading { locals, peers }
    }

    pub fn now() -> Reading {
        let locals = local_addresses().unwrap_or_default();
        let peers = if locals.iter().any(|l| in_range(*l)) {
            peers_within(&PEERS, FRESH, || {
                crate::tailscale::peer_addresses(crate::tailscale::Cli::find().as_ref())
            })
        } else {
            Vec::new()
        };
        Reading { locals, peers }
    }

    pub fn carries(&self, ip: IpAddr) -> bool {
        in_range(ip)
            && !self.locals.contains(&ip)
            && self.locals.iter().any(|l| in_range(*l))
            && self.peers.contains(&ip)
    }
}

type Cached = Mutex<Option<(Instant, Vec<IpAddr>)>>;

fn peers_within(
    cache: &Cached,
    fresh: Duration,
    read: impl FnOnce() -> Vec<IpAddr>,
) -> Vec<IpAddr> {
    let mut held = cache.lock().unwrap_or_else(|e| e.into_inner());
    if let Some((at, peers)) = held.as_ref() {
        if at.elapsed() < fresh {
            return peers.clone();
        }
    }
    let peers = read();
    *held = Some((Instant::now(), peers.clone()));
    peers
}

#[cfg(unix)]
pub fn local_addresses() -> std::io::Result<Vec<IpAddr>> {
    let mut list: *mut libc::ifaddrs = std::ptr::null_mut();
    unsafe {
        if libc::getifaddrs(&mut list) != 0 {
            return Err(std::io::Error::last_os_error());
        }
        let mut out = Vec::new();
        let mut node = list;
        while !node.is_null() {
            let n = &*node;
            if !n.ifa_addr.is_null() && n.ifa_flags & libc::IFF_UP as libc::c_uint != 0 {
                match i32::from((*n.ifa_addr).sa_family) {
                    libc::AF_INET => {
                        let a = &*(n.ifa_addr as *const libc::sockaddr_in);
                        out.push(IpAddr::V4(Ipv4Addr::from(u32::from_be(a.sin_addr.s_addr))));
                    }
                    libc::AF_INET6 => {
                        let a = &*(n.ifa_addr as *const libc::sockaddr_in6);
                        out.push(IpAddr::V6(Ipv6Addr::from(a.sin6_addr.s6_addr)));
                    }
                    _ => {}
                }
            }
            node = n.ifa_next;
        }
        libc::freeifaddrs(list);
        Ok(out)
    }
}

#[cfg(windows)]
pub fn local_addresses() -> std::io::Result<Vec<IpAddr>> {
    use windows_sys::Win32::Foundation::{ERROR_BUFFER_OVERFLOW, NO_ERROR};
    use windows_sys::Win32::NetworkManagement::IpHelper::{
        GetAdaptersAddresses, GAA_FLAG_SKIP_ANYCAST, GAA_FLAG_SKIP_DNS_SERVER,
        GAA_FLAG_SKIP_MULTICAST, IP_ADAPTER_ADDRESSES_LH,
    };
    use windows_sys::Win32::NetworkManagement::Ndis::IfOperStatusUp;
    use windows_sys::Win32::Networking::WinSock::{
        AF_INET, AF_INET6, AF_UNSPEC, SOCKADDR_IN, SOCKADDR_IN6,
    };
    let flags = GAA_FLAG_SKIP_ANYCAST | GAA_FLAG_SKIP_MULTICAST | GAA_FLAG_SKIP_DNS_SERVER;
    let mut size: u32 = 16 * 1024;
    let mut buf: Vec<u64>;
    loop {
        buf = vec![0u64; (size as usize).div_ceil(8)];
        let r = unsafe {
            GetAdaptersAddresses(
                u32::from(AF_UNSPEC),
                flags,
                std::ptr::null(),
                buf.as_mut_ptr() as *mut IP_ADAPTER_ADDRESSES_LH,
                &mut size,
            )
        };
        if r == NO_ERROR {
            break;
        }
        if r != ERROR_BUFFER_OVERFLOW {
            return Err(std::io::Error::from_raw_os_error(r as i32));
        }
    }
    let mut out = Vec::new();
    unsafe {
        let mut adapter = buf.as_ptr() as *const IP_ADAPTER_ADDRESSES_LH;
        while !adapter.is_null() {
            let a = &*adapter;
            if a.OperStatus == IfOperStatusUp {
                let mut unicast = a.FirstUnicastAddress;
                while !unicast.is_null() {
                    let u = &*unicast;
                    let sa = u.Address.lpSockaddr;
                    if !sa.is_null() {
                        match (*sa).sa_family {
                            AF_INET => {
                                let s = &*(sa as *const SOCKADDR_IN);
                                out.push(IpAddr::V4(Ipv4Addr::from(u32::from_be(
                                    s.sin_addr.S_un.S_addr,
                                ))));
                            }
                            AF_INET6 => {
                                let s = &*(sa as *const SOCKADDR_IN6);
                                out.push(IpAddr::V6(Ipv6Addr::from(s.sin6_addr.u.Byte)));
                            }
                            _ => {}
                        }
                    }
                    unicast = u.Next;
                }
            }
            adapter = a.Next;
        }
    }
    Ok(out)
}

#[cfg(not(any(unix, windows)))]
pub fn local_addresses() -> std::io::Result<Vec<IpAddr>> {
    Err(std::io::Error::other("no interface list on this system"))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ip(s: &str) -> IpAddr {
        s.parse().unwrap()
    }

    fn reading(locals: &[&str], peers: &[&str]) -> Reading {
        Reading::of(
            locals.iter().map(|s| ip(s)).collect(),
            peers.iter().map(|s| ip(s)).collect(),
        )
    }

    #[test]
    fn tailscale_carries_only_a_peer_and_only_with_a_tailscale_interface_here() {
        let lan = ["127.0.0.1", "192.168.1.5", "::1"];
        let tailnet = [
            "127.0.0.1",
            "192.168.1.5",
            "100.101.1.2",
            "fd7a:115c:a1e0::2",
        ];
        let peers = ["100.92.228.112", "100.64.0.1", "fd7a:115c:a1e0::1"];
        for target in peers {
            assert!(
                !reading(&lan, &peers).carries(ip(target)),
                "{target}: no Tailscale interface here, so it is ISP shared space or unreachable"
            );
            assert!(reading(&tailnet, &peers).carries(ip(target)), "{target}");
        }
        let here = reading(&tailnet, &peers);
        for stranger in ["100.64.9.9", "100.127.255.254", "fd7a:115c:a1e0::ffff"] {
            assert!(
                !here.carries(ip(stranger)),
                "{stranger}: in Tailscale's range but no machine on the tailnet"
            );
        }
        assert!(
            !reading(&tailnet, &[]).carries(ip("100.92.228.112")),
            "Tailscale named no peers"
        );
        assert!(!here.carries(ip("100.101.1.2")), "this computer");
        let mine = reading(&tailnet, &["100.101.1.2"]);
        assert!(!mine.carries(ip("100.101.1.2")), "this computer");
        let all = reading(
            &tailnet,
            &[
                "10.0.0.2",
                "192.168.1.20",
                "100.63.255.255",
                "100.128.0.1",
                "fd7a:115c:a1e1::1",
            ],
        );
        for elsewhere in [
            "10.0.0.2",
            "192.168.1.20",
            "100.63.255.255",
            "100.128.0.1",
            "fd7a:115c:a1e1::1",
            "::ffff:100.64.0.1",
        ] {
            assert!(!all.carries(ip(elsewhere)), "{elsewhere}");
        }
    }

    #[test]
    fn the_peers_are_read_again_only_after_they_go_stale() {
        let cache: Cached = Mutex::new(None);
        let reads = std::cell::Cell::new(0);
        let read = |peers: &str| {
            reads.set(reads.get() + 1);
            vec![ip(peers)]
        };
        let long = Duration::from_secs(60);
        assert_eq!(
            peers_within(&cache, long, || read("100.64.0.1")),
            [ip("100.64.0.1")]
        );
        assert_eq!(
            peers_within(&cache, long, || read("100.64.0.2")),
            [ip("100.64.0.1")],
            "a reading from a moment ago is reused"
        );
        assert_eq!(reads.get(), 1);
        assert_eq!(
            peers_within(&cache, Duration::ZERO, || read("100.64.0.2")),
            [ip("100.64.0.2")],
            "a stale reading is read again"
        );
        assert_eq!(reads.get(), 2);
    }

    #[test]
    fn the_interface_list_is_read() {
        let locals = local_addresses().unwrap();
        assert!(locals.iter().any(IpAddr::is_loopback), "{locals:?}");
    }
}
