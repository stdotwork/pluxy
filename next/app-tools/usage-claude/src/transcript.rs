//! Claude Code writes one line per content block of a response, each with the response's
//! `message.id` (and `requestId`) and usage, so the lines with one message ID (and request ID,
//! when they have one) are one message: the last line wins, at its own time.

use crate::hash;
use pluxy_program::Error;
use pluxy_usage::fields::{counts, model_name, timestamp};
use pluxy_usage::{LineReader, Sink, Tokens};
use serde_json::Value;
use std::collections::HashMap;

const CANCEL_EVERY: usize = 2048;
/// The model Claude Code names its own placeholder messages with.
const SYNTHETIC: &str = "<synthetic>";
pub const MAX_MESSAGES: usize = 100_000;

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

struct Message {
    time: Option<i64>,
    model: String,
    tokens: Tokens,
    key: Option<String>,
}

pub fn parse(lines: &mut LineReader, out: &mut dyn Out) -> Result<(), Error> {
    let mut messages: Vec<Message> = Vec::new();
    let mut by_id: HashMap<(String, String), usize> = HashMap::new();
    let mut n = 0usize;
    while let Some(line) = lines.next_line()? {
        n += 1;
        if n % CANCEL_EVERY == 1 && out.cancelled() {
            return Err(Error::cancelled());
        }
        let Ok(value) = serde_json::from_slice::<Value>(line) else {
            continue;
        };
        if let (Some((tokens, model)), Some(id)) = (
            usage(&value),
            value
                .pointer("/message/id")
                .and_then(Value::as_str)
                .filter(|id| !id.is_empty()),
        ) {
            let message = Message {
                time: timestamp(&value),
                model,
                tokens,
                key: key(&value, id),
            };
            let at = (
                id.to_string(),
                field(&value, "requestId").unwrap_or_default().to_string(),
            );
            match by_id.get(&at) {
                Some(&i) => messages[i] = message,
                None if messages.len() == MAX_MESSAGES => {
                    return Err(Error::internal(format!(
                        "more than {MAX_MESSAGES} messages, more rows than the hub keeps of a file"
                    )));
                }
                None => {
                    by_id.insert(at, messages.len());
                    messages.push(message);
                }
            }
            continue;
        }
        plain(&value, out)?;
    }
    for m in messages {
        let Some(time) = m.time else {
            continue;
        };
        match &m.key {
            Some(key) => out.event(time, &m.model, key, &m.tokens)?,
            None => out.row(time, &m.model, &m.tokens)?,
        }
    }
    Ok(())
}

fn plain(value: &Value, out: &mut dyn Out) -> Result<(), Error> {
    if let Some(items) = value
        .as_array()
        .or_else(|| value.get("messages").and_then(Value::as_array))
    {
        for item in items {
            plain(item, out)?;
        }
        return Ok(());
    }
    let (Some((tokens, model)), Some(time)) = (usage(value), timestamp(value)) else {
        return Ok(());
    };
    out.row(time, &model, &tokens)
}

fn usage(value: &Value) -> Option<(Tokens, String)> {
    let object = value.as_object()?;
    let holder = match object.get("message") {
        Some(Value::Object(message)) => message,
        _ => object,
    };
    let tokens = counts(holder.get("usage")?.as_object()?)?;
    let model = model_name(holder)
        .filter(|m| m != SYNTHETIC)
        .unwrap_or_default();
    Some((tokens, model))
}

fn field<'a>(value: &'a Value, name: &str) -> Option<&'a str> {
    value
        .get(name)
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
}

fn key(value: &Value, id: &str) -> Option<String> {
    if let Some(request) = field(value, "requestId") {
        Some(hash(&["request", id, request]))
    } else {
        field(value, "sessionId").map(|session| hash(&["session", id, session]))
    }
}
