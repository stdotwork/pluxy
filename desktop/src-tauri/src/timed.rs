use crate::owned::Leader;
use std::io::Read;
use std::process::ExitStatus;
use std::sync::mpsc;
use std::time::{Duration, Instant};

pub(crate) const LEFTOVER_LIMIT: Duration = Duration::from_millis(500);
const MAX_OUTPUT: u64 = 8 << 20;

pub(crate) struct Drained(mpsc::Receiver<Vec<u8>>);

pub(crate) fn drain(from: Option<impl Read + Send + 'static>) -> Drained {
    let (tx, rx) = mpsc::channel();
    std::thread::spawn(move || {
        let mut out = Vec::new();
        if let Some(r) = from {
            let _ = r.take(MAX_OUTPUT).read_to_end(&mut out);
        }
        let _ = tx.send(out);
    });
    Drained(rx)
}

impl Drained {
    pub(crate) fn until(&self, deadline: Instant) -> Option<Vec<u8>> {
        self.0
            .recv_timeout(deadline.saturating_duration_since(Instant::now()))
            .ok()
    }
}

pub(crate) trait Waiting {
    fn state(&self) -> Leader;
    fn stop(&mut self);
    fn reap(&mut self) -> std::io::Result<ExitStatus>;
}

impl Waiting for crate::owned::Child {
    fn state(&self) -> Leader {
        crate::owned::leader(self)
    }

    fn stop(&mut self) {
        crate::owned::kill_group(self);
    }

    fn reap(&mut self) -> std::io::Result<ExitStatus> {
        self.wait()
    }
}

pub(crate) struct Finished {
    pub(crate) status: ExitStatus,
    pub(crate) stdout: Vec<u8>,
    pub(crate) stderr: Vec<u8>,
}

pub(crate) enum Waited {
    Done(Finished),
    TimedOut,
    Lost,
}

pub(crate) fn wait(
    child: &mut impl Waiting,
    out: &Drained,
    err: &Drained,
    limit: Duration,
) -> std::io::Result<Waited> {
    let deadline = Instant::now() + limit;
    loop {
        match child.state() {
            Leader::Exited => break,
            Leader::Running if Instant::now() < deadline => {
                std::thread::sleep(Duration::from_millis(20))
            }
            Leader::Running => {
                child.stop();
                let _ = child.reap();
                return Ok(Waited::TimedOut);
            }
            Leader::Gone => {
                child.stop();
                let _ = child.reap();
                return Ok(Waited::Lost);
            }
        }
    }
    let mut stdout = out.until(deadline);
    let mut stderr = err.until(deadline);
    if stdout.is_none() || stderr.is_none() {
        child.stop();
        let after = Instant::now() + LEFTOVER_LIMIT;
        stdout = stdout.or_else(|| out.until(after));
        stderr = stderr.or_else(|| err.until(after));
    }
    let status = child.reap()?;
    Ok(Waited::Done(Finished {
        status,
        stdout: stdout.unwrap_or_default(),
        stderr: stderr.unwrap_or_default(),
    }))
}
