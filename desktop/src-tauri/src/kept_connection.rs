use std::net::{IpAddr, SocketAddr, UdpSocket};
use std::time::{Duration, SystemTime};
use ureq::unversioned::transport::{Buffers, ConnectionDetails, Connector, NextTimeout, Transport};

pub const MAX_IDLE: usize = 16;
pub const MAX_IDLE_AGE: Duration = Duration::from_secs(75);

#[derive(Debug)]
pub struct Keep;

impl Connector<Box<dyn Transport>> for Keep {
    type Out = Box<dyn Transport>;

    fn connect(
        &self,
        details: &ConnectionDetails,
        chained: Option<Self::Out>,
    ) -> Result<Option<Self::Out>, ureq::Error> {
        Ok(chained.map(|inner| {
            Box::new(KeptConnection {
                inner,
                last_read_by_wall_clock: SystemTime::now(),
                routes: details.addrs.iter().map(|a| Route::to(*a)).collect(),
            }) as Self::Out
        }))
    }
}

#[derive(Debug, PartialEq)]
struct Route {
    to: SocketAddr,
    from: Option<IpAddr>,
}

impl Route {
    fn to(to: SocketAddr) -> Route {
        let any: SocketAddr = match to {
            SocketAddr::V4(_) => ([0; 4], 0).into(),
            SocketAddr::V6(_) => ([0u16; 8], 0).into(),
        };
        let from = UdpSocket::bind(any)
            .and_then(|s| s.connect(to).and_then(|()| s.local_addr()))
            .ok()
            .map(|a| a.ip());
        Route { to, from }
    }

    fn unchanged(&self) -> bool {
        Route::to(self.to) == *self
    }
}

#[derive(Debug)]
struct KeptConnection {
    inner: Box<dyn Transport>,
    last_read_by_wall_clock: SystemTime,
    routes: Vec<Route>,
}

impl Transport for KeptConnection {
    fn buffers(&mut self) -> &mut dyn Buffers {
        self.inner.buffers()
    }

    fn transmit_output(&mut self, amount: usize, timeout: NextTimeout) -> Result<(), ureq::Error> {
        self.inner.transmit_output(amount, timeout)
    }

    fn await_input(&mut self, timeout: NextTimeout) -> Result<bool, ureq::Error> {
        let read = self.inner.await_input(timeout);
        self.last_read_by_wall_clock = SystemTime::now();
        read
    }

    fn is_open(&mut self) -> bool {
        self.last_read_by_wall_clock
            .elapsed()
            .is_ok_and(|e| e < MAX_IDLE_AGE)
            && self.routes.iter().all(Route::unchanged)
            && self.inner.is_open()
    }

    fn is_tls(&self) -> bool {
        self.inner.is_tls()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use ureq::unversioned::transport::LazyBuffers;

    #[derive(Debug)]
    struct Open(LazyBuffers);

    impl Transport for Open {
        fn buffers(&mut self) -> &mut dyn Buffers {
            &mut self.0
        }
        fn transmit_output(&mut self, _: usize, _: NextTimeout) -> Result<(), ureq::Error> {
            Ok(())
        }
        fn await_input(&mut self, _: NextTimeout) -> Result<bool, ureq::Error> {
            Ok(false)
        }
        fn is_open(&mut self) -> bool {
            true
        }
    }

    fn kept(last_read_by_wall_clock: SystemTime, routes: Vec<Route>) -> KeptConnection {
        KeptConnection {
            inner: Box::new(Open(LazyBuffers::new(1, 1))),
            last_read_by_wall_clock,
            routes,
        }
    }

    #[test]
    fn a_connection_idle_past_the_limit_by_the_wall_clock_is_not_reused() {
        let now = SystemTime::now();
        assert!(kept(now, vec![]).is_open());
        assert!(kept(now - Duration::from_secs(40), vec![]).is_open());
        assert!(!kept(now - MAX_IDLE_AGE, vec![]).is_open());
        assert!(!kept(now + Duration::from_secs(3600), vec![]).is_open());
    }

    #[test]
    fn a_connection_is_not_reused_once_this_computer_reaches_core_from_another_address() {
        let now = SystemTime::now();
        let core: SocketAddr = "127.0.0.1:8317".parse().unwrap();
        let here = Route::to(core);
        assert_eq!(here.from, Some("127.0.0.1".parse().unwrap()));
        assert!(kept(now, vec![here]).is_open());
        let before = |from: Option<&str>| Route {
            to: core,
            from: from.map(|ip| ip.parse().unwrap()),
        };
        assert!(!kept(now, vec![before(Some("192.0.2.7"))]).is_open());
        assert!(!kept(now, vec![before(None)]).is_open());
        assert!(!kept(now, vec![Route::to(core), before(Some("192.0.2.7"))]).is_open());
    }
}
