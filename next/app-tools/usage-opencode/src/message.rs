//! OpenCode's `tokens` are `{input, output, reasoning, cache: {read, write}}`, input without cache
//! reads and writes, output the visible output without reasoning (OpenCode's
//! `packages/core/src/session/usage.ts`); a provider total some older messages carry is not used.

use crate::hash;
use pluxy_program::Error;
use pluxy_usage::fields::{clean_model, count, timestamp};
use pluxy_usage::{Sink, Tokens, MAX_COUNT};
use serde_json::{Map, Value};

pub trait Out {
    fn event(&mut self, time: i64, model: &str, key: &str, tokens: &Tokens) -> Result<(), Error>;
    fn revise(&mut self, size: u64, mtime_ns: i64) -> Result<(), Error>;
    fn cancelled(&self) -> bool;
}

impl Out for Sink<'_> {
    fn event(&mut self, time: i64, model: &str, key: &str, tokens: &Tokens) -> Result<(), Error> {
        Sink::event(self, time, model, key, tokens)
    }

    fn revise(&mut self, size: u64, mtime_ns: i64) -> Result<(), Error> {
        Sink::revise(self, size, mtime_ns)
    }

    fn cancelled(&self) -> bool {
        Sink::cancelled(self)
    }
}

#[derive(Debug, PartialEq, Eq)]
pub struct Usage {
    pub time: i64,
    pub model: String,
    pub tokens: Tokens,
}

pub fn key(id: &str, session: &str) -> String {
    hash(&["opencode", id, session])
}

pub fn tokens(t: &Map<String, Value>) -> Option<Tokens> {
    let n = |v: Option<&Value>| v.and_then(count).unwrap_or(0).min(MAX_COUNT);
    let cache = t.get("cache").and_then(Value::as_object);
    let input = n(t.get("input"));
    let output = n(t.get("output"));
    let reasoning = n(t.get("reasoning"));
    let cache_read = n(cache.and_then(|c| c.get("read")));
    let cache_write = n(cache.and_then(|c| c.get("write")));
    let output = output.saturating_add(reasoning).min(MAX_COUNT);
    let total = [input, output, cache_read, cache_write]
        .iter()
        .fold(0u64, |a, b| a.saturating_add(*b))
        .min(MAX_COUNT);
    Some(Tokens {
        input,
        output,
        cache_read,
        cache_write,
        reasoning,
        total,
        samples: 1,
    })
}

fn model(data: &Map<String, Value>) -> String {
    data.get("modelID")
        .and_then(Value::as_str)
        .or_else(|| {
            data.get("model")
                .and_then(|m| m.get("id"))
                .and_then(Value::as_str)
        })
        .map(clean_model)
        .unwrap_or_default()
}

pub fn usage(data: &Value, time: Option<i64>) -> Option<Usage> {
    let object = data.as_object()?;
    let tokens = tokens(object.get("tokens")?.as_object()?)?;
    let time = timestamp(data).or_else(|| time.map(|ms| ms.div_euclid(1000)))?;
    Some(Usage {
        time,
        model: model(object),
        tokens,
    })
}

pub fn is_assistant(data: &Value) -> bool {
    data.get("role").and_then(Value::as_str) == Some("assistant")
}

pub fn json_file(value: &Value, id: &str, session: &str, out: &mut dyn Out) -> Result<(), Error> {
    if !is_assistant(value) {
        return Ok(());
    }
    let Some(u) = usage(value, None) else {
        return Ok(());
    };
    out.event(u.time, &u.model, &key(id, session), &u.tokens)
}
