use crate::hash;
use pluxy_program::Error;
use pluxy_usage::fields::{clean_model, count, date, rfc3339};
use pluxy_usage::{LineReader, Sink, Tokens};
use serde_json::{Map, Value};
use std::collections::HashSet;

const CANCEL_EVERY: usize = 2048;

pub trait Out {
    fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error>;
    fn event(&mut self, time: i64, model: &str, key: &str, tokens: &Tokens) -> Result<(), Error>;
    fn cancelled(&self) -> bool;
}

impl Out for Sink<'_> {
    fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error> {
        Sink::row(self, time, model, tokens)
    }

    fn event(&mut self, time: i64, model: &str, key: &str, tokens: &Tokens) -> Result<(), Error> {
        Sink::event(self, time, model, key, tokens)
    }

    fn cancelled(&self) -> bool {
        Sink::cancelled(self)
    }
}

pub fn parse(lines: &mut LineReader, out: &mut dyn Out) -> Result<(), Error> {
    let mut n = 0usize;
    let mut seen = HashSet::new();
    while let Some(line) = lines.next_line()? {
        n += 1;
        if n % CANCEL_EVERY == 1 && out.cancelled() {
            return Err(Error::cancelled());
        }
        let Ok(value) = serde_json::from_slice::<Value>(line) else {
            continue;
        };
        let Some((usage, model, message)) = usage_of(&value) else {
            continue;
        };
        let Some(tokens) = tokens(usage) else {
            continue;
        };
        let Some(time) = time(&value, message) else {
            continue;
        };
        match key(&value) {
            Some(key) if !seen.insert(key.clone()) => {}
            Some(key) => out.event(time, &model, &key, &tokens)?,
            None => out.row(time, &model, &tokens)?,
        }
    }
    Ok(())
}

fn key(entry: &Value) -> Option<String> {
    let field = |name: &str| {
        entry
            .get(name)
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
    };
    Some(hash(&["entry", field("id")?, field("timestamp")?]))
}

fn usage_of(entry: &Value) -> Option<(&Map<String, Value>, String, Option<&Value>)> {
    match entry.get("type")?.as_str()? {
        "message" => {
            let message = entry.get("message")?;
            let usage = message.get("usage")?.as_object()?;
            let model = ["responseModel", "model"]
                .iter()
                .find_map(|key| message.get(*key).and_then(Value::as_str))
                .map(clean_model)
                .filter(|name| !name.is_empty());
            Some((usage, model.unwrap_or_default(), Some(message)))
        }
        "usage" | "model_usage" | "compaction" | "branch_summary" => {
            let usage = entry.get("usage")?.as_object()?;
            let model = entry
                .get("model")
                .and_then(Value::as_str)
                .map(clean_model)
                .unwrap_or_default();
            Some((usage, model, None))
        }
        _ => None,
    }
}

fn tokens(usage: &Map<String, Value>) -> Option<Tokens> {
    let get = |key: &str| usage.get(key).and_then(count);
    let reasoning = get("reasoning").or_else(|| get("reasoningTokens"));
    let own_total = get("totalTokens");
    if get("input").is_none()
        && get("output").is_none()
        && get("cacheRead").is_none()
        && get("cacheWrite").is_none()
        && reasoning.is_none()
        && own_total.is_none()
    {
        return None;
    }
    let (input, output) = (get("input").unwrap_or(0), get("output").unwrap_or(0));
    let (cache_read, cache_write) = (
        get("cacheRead").unwrap_or(0),
        get("cacheWrite").unwrap_or(0),
    );
    let sum = input
        .saturating_add(output)
        .saturating_add(cache_read)
        .saturating_add(cache_write);
    Some(Tokens {
        input,
        output,
        cache_read,
        cache_write,
        reasoning: reasoning.unwrap_or(0),
        total: own_total.unwrap_or(sum),
        samples: 1,
    })
}

fn time(entry: &Value, message: Option<&Value>) -> Option<i64> {
    entry
        .get("timestamp")
        .and_then(stamp)
        .or_else(|| message?.get("timestamp").and_then(stamp))
}

fn stamp(field: &Value) -> Option<i64> {
    if let Some(text) = field.as_str() {
        return rfc3339(text).or_else(|| date(text));
    }
    let n = field.as_f64().filter(|n| n.is_finite())?;
    let millis = if n.abs() > 10_000_000_000.0 {
        n
    } else {
        n * 1000.0
    };
    (millis >= i64::MIN as f64 && millis <= i64::MAX as f64)
        .then(|| (millis as i64).div_euclid(1000))
}
