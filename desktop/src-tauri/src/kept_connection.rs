use std::time::{Duration, SystemTime};
use ureq::unversioned::transport::{Buffers, ConnectionDetails, Connector, NextTimeout, Transport};

pub const MAX_IDLE: usize = 10;
pub const MAX_IDLE_AGE: Duration = Duration::from_secs(15);

#[derive(Debug)]
pub struct Keep;

impl Connector<Box<dyn Transport>> for Keep {
    type Out = Box<dyn Transport>;

    fn connect(
        &self,
        _: &ConnectionDetails,
        chained: Option<Self::Out>,
    ) -> Result<Option<Self::Out>, ureq::Error> {
        Ok(chained.map(|inner| {
            Box::new(KeptConnection {
                inner,
                last_read_by_wall_clock: SystemTime::now(),
            }) as Self::Out
        }))
    }
}

#[derive(Debug)]
struct KeptConnection {
    inner: Box<dyn Transport>,
    last_read_by_wall_clock: SystemTime,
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
            .is_ok_and(|idle| idle < MAX_IDLE_AGE)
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

    #[test]
    fn a_connection_idle_past_the_limit_by_the_wall_clock_is_not_reused() {
        let open = |last_read_by_wall_clock| {
            KeptConnection {
                inner: Box::new(Open(LazyBuffers::new(1, 1))),
                last_read_by_wall_clock,
            }
            .is_open()
        };
        let now = SystemTime::now();
        assert!(open(now));
        assert!(open(now - MAX_IDLE_AGE / 2));
        assert!(!open(now - MAX_IDLE_AGE));
        assert!(!open(now + Duration::from_secs(3600)));
    }
}
