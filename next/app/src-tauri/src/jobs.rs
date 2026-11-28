use crate::program::{CallError, Feed};
use serde_json::{json, Value};
use std::collections::VecDeque;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Condvar, Mutex};
use std::time::Duration;

pub const WINDOW: u64 = 4;
pub const MAX_BATCH: usize = 48 << 10;
pub const MAX_PER_CONSUMER: usize = 4;
pub const MAX_JOBS: usize = 16;
const BATCH_FIELDS: &[&str] = &["type", "id", "value"];

fn fail(code: &str, message: impl Into<String>) -> CallError {
    CallError {
        code: code.into(),
        message: message.into(),
        unknown: false,
    }
}

static IDS: AtomicU64 = AtomicU64::new(1);

#[derive(Default)]
struct State {
    queue: VecDeque<(u64, Value)>,
    received: u64,
    acked: u64,
    why: Option<CallError>,
    done: Option<Result<Value, CallError>>,
}

type Ack = Box<dyn Fn(u64) + Send + Sync>;

pub struct Job {
    pub id: String,
    pub consumer: String,
    pub producer: String,
    pub kind: String,
    pub cancel: Arc<AtomicBool>,
    state: Mutex<State>,
    changed: Condvar,
    ack: Mutex<Option<Ack>>,
}

pub enum Next {
    Batch(u64, Value),
    End(Value),
}

impl Job {
    fn new(consumer: &str, producer: &str, kind: &str) -> Job {
        Job {
            id: format!("j-{}", IDS.fetch_add(1, Ordering::SeqCst)),
            consumer: consumer.into(),
            producer: producer.into(),
            kind: kind.into(),
            cancel: Arc::new(AtomicBool::new(false)),
            state: Mutex::new(State::default()),
            changed: Condvar::new(),
            ack: Mutex::new(None),
        }
    }

    pub fn end(&self, why: CallError) {
        let mut s = self.state.lock().unwrap();
        if s.why.is_none() {
            s.why = Some(why);
        }
        s.queue.clear();
        self.cancel.store(true, Ordering::SeqCst);
        self.changed.notify_all();
    }

    pub fn finished(&self, r: Result<Value, CallError>) {
        self.state.lock().unwrap().done = Some(r);
        self.changed.notify_all();
    }

    pub fn next(&self) -> Next {
        let mut s = self.state.lock().unwrap();
        loop {
            if let Some(e) = &s.why {
                return Next::End(ending(e));
            }
            match &s.done {
                Some(Err(e)) => return Next::End(ending(e)),
                Some(Ok(out)) if s.queue.is_empty() => {
                    return Next::End(json!({"event": "done", "output": out}))
                }
                _ => {}
            }
            if let Some((n, v)) = s.queue.pop_front() {
                return Next::Batch(n, v);
            }
            s = self
                .changed
                .wait_timeout(s, Duration::from_millis(100))
                .unwrap()
                .0;
        }
    }

    pub fn acknowledged(&self, n: u64) {
        self.state.lock().unwrap().acked = n;
        if let Some(ack) = self.ack.lock().unwrap().as_ref() {
            ack(n);
        }
    }
}

fn ending(e: &CallError) -> Value {
    let event = if e.code == "cancelled" {
        "cancelled"
    } else {
        "failed"
    };
    json!({"event": event, "error": {"code": e.code, "message": e.message}})
}

impl Feed for Job {
    fn job(&self) -> Value {
        json!({"id": self.id, "kind": self.kind, "window": WINDOW})
    }

    fn batch(&self, frame: &Value) {
        if let Some(f) = frame
            .as_object()
            .and_then(|m| m.keys().find(|k| !BATCH_FIELDS.contains(&k.as_str())))
        {
            return self.end(fail(
                "permission",
                format!(
                    "{} sent a batch naming {f:?}: a batch is only its value, and the host names its source",
                    self.producer
                ),
            ));
        }
        let value = frame.get("value").cloned().unwrap_or(Value::Null);
        if serde_json::to_vec(&value).map_or(usize::MAX, |b| b.len()) > MAX_BATCH {
            return self.end(fail(
                "invalid_request",
                format!(
                    "{} sent a batch larger than {MAX_BATCH} bytes",
                    self.producer
                ),
            ));
        }
        let mut s = self.state.lock().unwrap();
        if s.why.is_some() {
            return;
        }
        if s.received - s.acked >= WINDOW {
            drop(s);
            return self.end(fail(
                "extension_protocol",
                format!(
                    "{} sent more than {WINDOW} batches that were not acknowledged",
                    self.producer
                ),
            ));
        }
        s.received += 1;
        let n = s.received;
        s.queue.push_back((n, value));
        self.changed.notify_all();
    }

    fn attach(&self, ack: Option<Ack>) {
        *self.ack.lock().unwrap() = ack;
    }
}

pub fn pump(
    job: &Job,
    source: &Value,
    mut deliver: impl FnMut(Value, bool) -> Result<(), CallError>,
    valid: impl Fn() -> Result<(), CallError>,
    consumer_valid: impl Fn() -> bool,
) {
    let mut batches = 0u64;
    loop {
        match job.next() {
            Next::Batch(n, value) => {
                if let Err(e) = valid() {
                    job.end(fail(
                        "cancelled",
                        format!("its registration ended: {}", e.message),
                    ));
                    continue;
                }
                let envelope = json!({"job": job.id, "kind": job.kind, "seq": n,
                    "event": "batch", "value": value, "source": source});
                match deliver(envelope, false) {
                    Ok(()) => {
                        batches += 1;
                        job.acknowledged(n);
                    }
                    Err(e) => job.end(fail(
                        &e.code,
                        format!("{} did not take batch {n}: {}", job.consumer, e.message),
                    )),
                }
            }
            Next::End(mut end) => {
                if end["event"] == "done" {
                    if let Err(e) = valid() {
                        end = ending(&fail(
                            "cancelled",
                            format!("its registration ended: {}", e.message),
                        ));
                    } else if serde_json::to_vec(&end["output"]).map_or(usize::MAX, |b| b.len())
                        > MAX_BATCH
                    {
                        end = ending(&fail(
                            "invalid_request",
                            format!(
                                "{}'s output is larger than {MAX_BATCH} bytes, which a delivery cannot carry",
                                job.producer
                            ),
                        ));
                    }
                }
                if consumer_valid() {
                    end["job"] = json!(job.id);
                    end["kind"] = json!(job.kind);
                    end["batches"] = json!(batches);
                    end["source"] = source.clone();
                    let _ = deliver(end, true);
                }
                return;
            }
        }
    }
}

#[derive(Default)]
pub struct Jobs {
    all: Mutex<Vec<Arc<Job>>>,
}

impl Jobs {
    pub fn add(&self, consumer: &str, producer: &str, kind: &str) -> Result<Arc<Job>, CallError> {
        let mut all = self.all.lock().unwrap();
        if all.len() >= MAX_JOBS {
            return Err(fail(
                "unavailable",
                format!("the host runs {MAX_JOBS} jobs already"),
            ));
        }
        if all.iter().filter(|j| j.consumer == consumer).count() >= MAX_PER_CONSUMER {
            return Err(fail(
                "unavailable",
                format!("{consumer} has {MAX_PER_CONSUMER} jobs under way already"),
            ));
        }
        let job = Arc::new(Job::new(consumer, producer, kind));
        all.push(Arc::clone(&job));
        Ok(job)
    }

    pub fn start<G>(
        &self,
        consumer: &str,
        producer: &str,
        kind: &str,
        grant: impl FnOnce(&Arc<AtomicBool>) -> Result<G, CallError>,
    ) -> Result<(Arc<Job>, G), CallError> {
        let job = self.add(consumer, producer, kind)?;
        let r = grant(&job.cancel).and_then(|g| match job.state.lock().unwrap().why.clone() {
            Some(why) => Err(fail(
                "cancelled",
                format!("it ended while it started: {}", why.message),
            )),
            None => Ok(g),
        });
        match r {
            Ok(g) => Ok((job, g)),
            Err(e) => {
                self.remove(&job);
                Err(e)
            }
        }
    }

    pub fn remove(&self, job: &Arc<Job>) {
        self.all.lock().unwrap().retain(|j| !Arc::ptr_eq(j, job));
    }

    pub fn cancel(&self, consumer: &str, id: &str) -> Result<(), CallError> {
        let job = self
            .all
            .lock()
            .unwrap()
            .iter()
            .find(|j| j.id == id && j.consumer == consumer)
            .cloned()
            .ok_or_else(|| {
                fail(
                    "permission",
                    format!("{consumer} has no job {id} under way"),
                )
            })?;
        job.end(fail("cancelled", format!("{consumer} cancelled it")));
        Ok(())
    }

    pub fn revoke(&self, package: &str) {
        let all: Vec<Arc<Job>> = self.all.lock().unwrap().clone();
        for j in all {
            if j.consumer == package || j.producer == package {
                j.end(fail(
                    "cancelled",
                    format!("{package} changed: its registration ended"),
                ));
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn batch(v: Value) -> Value {
        json!({"type": "progress", "id": "c-1", "value": v})
    }

    fn delivered(job: &Job, valid: bool) -> Vec<Value> {
        let got = Mutex::new(Vec::new());
        pump(
            job,
            &json!({"package": "p"}),
            |e, _| {
                got.lock().unwrap().push(e);
                Ok(())
            },
            || {
                if valid {
                    Ok(())
                } else {
                    Err(fail("permission", "p changed"))
                }
            },
            || true,
        );
        got.into_inner().unwrap()
    }

    #[test]
    fn batches_are_delivered_in_order_acknowledged_then_the_end() {
        let job = Job::new("c", "p", "c/items");
        let acks = Arc::new(Mutex::new(Vec::new()));
        let a = Arc::clone(&acks);
        job.attach(Some(Box::new(move |n| a.lock().unwrap().push(n))));
        for n in 1..=3 {
            job.batch(&batch(json!({"n": n})));
        }
        job.finished(Ok(json!({"sent": 3})));
        let got = delivered(&job, true);
        assert_eq!(got.len(), 4, "{got:?}");
        for (i, e) in got[..3].iter().enumerate() {
            assert_eq!(e["seq"], i as u64 + 1);
            assert_eq!(e["value"]["n"], i as u64 + 1);
            assert_eq!(e["source"]["package"], "p");
        }
        assert_eq!(got[3]["event"], "done");
        assert_eq!(got[3]["batches"], 3);
        assert_eq!(*acks.lock().unwrap(), vec![1, 2, 3]);
    }

    #[test]
    fn a_batch_past_the_window_fails_the_job_and_nothing_more_is_delivered() {
        let job = Job::new("c", "p", "c/items");
        for n in 1..=WINDOW {
            job.batch(&batch(json!({"n": n})));
        }
        assert!(!job.cancel.load(Ordering::SeqCst));
        job.batch(&batch(json!({"n": 5})));
        assert!(job.cancel.load(Ordering::SeqCst));
        let got = delivered(&job, true);
        assert_eq!(got.len(), 1, "{got:?}");
        assert_eq!(got[0]["event"], "failed");
        assert!(got[0]["error"]["message"]
            .as_str()
            .unwrap()
            .contains("not acknowledged"));
    }

    #[test]
    fn a_batch_naming_a_source_or_too_large_fails_the_job() {
        let job = Job::new("c", "p", "c/items");
        let mut forged = batch(json!({"n": 1}));
        forged["source"] = json!({"package": "q"});
        job.batch(&forged);
        assert!(
            job.cancel.load(Ordering::SeqCst),
            "a forged batch ends its job"
        );
        let got = delivered(&job, true);
        assert_eq!(got.len(), 1);
        assert_eq!(got[0]["error"]["code"], "permission");
        let job = Job::new("c", "p", "c/items");
        job.batch(&batch(json!({"pad": "x".repeat(MAX_BATCH)})));
        assert!(
            job.cancel.load(Ordering::SeqCst),
            "a batch too large ends its job"
        );
        let got = delivered(&job, true);
        assert_eq!(got.len(), 1);
        assert!(got[0]["error"]["message"]
            .as_str()
            .unwrap()
            .contains("larger"));
    }

    #[test]
    fn a_changed_side_cancels_the_job_before_its_next_batch() {
        let job = Job::new("c", "p", "c/items");
        job.batch(&batch(json!({"n": 1})));
        job.finished(Ok(json!({})));
        let got = delivered(&job, false);
        assert_eq!(got.len(), 1, "{got:?}");
        assert_eq!(got[0]["event"], "cancelled");
        assert_eq!(got[0]["batches"], 0);
    }

    #[test]
    fn a_done_end_needs_both_sides_and_an_output_that_fits() {
        let job = Job::new("c", "p", "c/items");
        job.finished(Ok(json!({"sent": 0})));
        let got = delivered(&job, false);
        assert_eq!(got.len(), 1, "{got:?}");
        assert_eq!(got[0]["event"], "cancelled", "{got:?}");
        let job = Job::new("c", "p", "c/items");
        job.finished(Ok(json!({"pad": "x".repeat(MAX_BATCH)})));
        let got = delivered(&job, true);
        assert_eq!(got.len(), 1, "{got:?}");
        assert_eq!(got[0]["event"], "failed", "{got:?}");
        assert!(got[0]["error"]["message"]
            .as_str()
            .unwrap()
            .contains("larger"));
        let job = Job::new("c", "p", "c/items");
        job.finished(Ok(json!({"sent": 0})));
        assert_eq!(delivered(&job, true)[0]["event"], "done");
    }

    #[test]
    fn a_revocation_while_a_job_starts_refuses_it() {
        let jobs = Jobs::default();
        let (job, ()) = jobs.start("c", "p", "c/items", |_| Ok(())).unwrap();
        assert!(!job.cancel.load(Ordering::SeqCst));
        jobs.remove(&job);
        let e = jobs
            .start("c", "p", "c/items", |_| {
                jobs.revoke("p");
                Ok(())
            })
            .err()
            .unwrap();
        assert_eq!(e.code, "cancelled", "{e:?}");
        let e = jobs
            .start("c", "p", "c/items", |_| -> Result<(), CallError> {
                Err(fail("permission", "no"))
            })
            .err()
            .unwrap();
        assert_eq!(e.code, "permission");
        for _ in 0..MAX_PER_CONSUMER {
            jobs.add("c", "p", "c/items").unwrap();
        }
    }

    #[test]
    fn a_grant_waiting_on_a_confirmation_is_told_of_a_revocation_by_the_jobs_cancel_flag() {
        let jobs = Jobs::default();
        let e = jobs
            .start("c", "p", "c/items", |cancel| {
                assert!(!cancel.load(Ordering::SeqCst));
                jobs.revoke("p");
                assert!(
                    cancel.load(Ordering::SeqCst),
                    "the flag the grant waits on was not set by the revocation"
                );
                Ok(())
            })
            .err()
            .unwrap();
        assert_eq!(e.code, "cancelled", "{e:?}");
    }

    #[test]
    fn jobs_are_bounded_and_only_their_consumer_cancels_them() {
        let jobs = Jobs::default();
        let mine: Vec<_> = (0..MAX_PER_CONSUMER)
            .map(|_| jobs.add("c", "p", "c/items").unwrap())
            .collect();
        let e = jobs.add("c", "p", "c/items").err().unwrap();
        assert_eq!(e.code, "unavailable");
        let other = jobs.add("d", "p", "d/items").unwrap();
        assert_ne!(mine[0].id, mine[1].id);
        assert_eq!(
            jobs.cancel("d", &mine[0].id).unwrap_err().code,
            "permission"
        );
        assert!(!mine[0].cancel.load(Ordering::SeqCst));
        jobs.cancel("c", &mine[0].id).unwrap();
        assert!(mine[0].cancel.load(Ordering::SeqCst));
        jobs.revoke("p");
        assert!(mine.iter().all(|j| j.cancel.load(Ordering::SeqCst)));
        assert!(other.cancel.load(Ordering::SeqCst));
        jobs.remove(&mine[0]);
        assert!(jobs.add("c", "p", "c/items").is_ok());
    }
}
