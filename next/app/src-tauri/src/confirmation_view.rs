use super::*;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Tone {
    Warn,
    Muted,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct Callout {
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub tone: Tone,
    pub text: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(crate) struct Words {
    pub title: String,
    pub facts: Vec<String>,
    pub summary: String,
    pub callout: Option<Callout>,
    pub effects: Vec<String>,
    pub add_on: Option<String>,
    pub request: Option<String>,
    pub can_do: Vec<String>,
    pub uses: Vec<String>,
    pub jobs: Vec<String>,
    pub secrets: Vec<String>,
    pub lifetime: Option<String>,
    pub input: Vec<String>,
    pub program_file: bool,
}

impl Words {
    pub(crate) fn text(&self) -> String {
        let mut parts = vec![&self.title];
        parts.extend(self.facts.iter());
        if !self.summary.is_empty() {
            parts.push(&self.summary);
        }
        if let Some(c) = &self.callout {
            parts.push(&c.text);
        }
        parts.extend(self.effects.iter());
        parts
            .into_iter()
            .map(|p| line(p))
            .collect::<Vec<_>>()
            .join("\n")
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct View {
    pub title: String,
    pub facts: String,
    pub summary: String,
    pub callout: Option<Callout>,
    pub effects: Vec<String>,
    pub details: Vec<(&'static str, String)>,
}

impl View {
    #[cfg_attr(all(target_os = "linux", not(test)), allow(dead_code))]
    pub(crate) fn words(&self) -> String {
        let mut parts = vec![self.title.clone()];
        for part in [&self.facts, &self.summary] {
            if !part.is_empty() {
                parts.push(part.clone());
            }
        }
        if let Some(c) = &self.callout {
            parts.push(c.text.clone());
        }
        if !self.effects.is_empty() {
            let bullets: Vec<String> = self.effects.iter().map(|e| format!("• {e}")).collect();
            parts.push(format!("{}\n{}", text::GO_AHEAD, bullets.join("\n")));
        }
        parts.join("\n\n")
    }

    #[cfg_attr(all(target_os = "linux", not(test)), allow(dead_code))]
    pub(crate) fn details_text(&self) -> Option<String> {
        if self.details.is_empty() {
            return None;
        }
        let rows: Vec<String> = self
            .details
            .iter()
            .map(|(label, value)| format!("{label}: {}", value.replace('\n', "\n    ")))
            .collect();
        Some(rows.join("\n"))
    }
}

fn line(s: &str) -> String {
    escape_format_characters(s)
}

fn lines(items: &[String]) -> String {
    items.iter().map(|s| line(s)).collect::<Vec<_>>().join("\n")
}

fn path(p: &Path) -> String {
    line(&p.display().to_string())
}

fn signed_by(signer: &str) -> String {
    match signer.strip_prefix("none: ") {
        Some(why) => format!("no one: {why}"),
        None if signer == "unsigned" => "no one".into(),
        None => signer.into(),
    }
}

fn plain_view(what: &str) -> View {
    let (first, rest) = what.split_once("\n\n").unwrap_or((what, ""));
    let (title, summary) = if first.trim_end().ends_with('?') {
        (escape_lines(first), escape_lines(rest))
    } else {
        (text::GO_AHEAD_TITLE.to_string(), escape_lines(what))
    };
    View {
        title,
        facts: String::new(),
        summary,
        callout: None,
        effects: Vec::new(),
        details: Vec::new(),
    }
}

pub(super) fn build(p: &Prepared) -> View {
    if p.own || p.plain {
        return plain_view(&p.exact.what);
    }
    let exact = &p.exact;
    let fallback = Words {
        title: text::GO_AHEAD_TITLE.into(),
        summary: exact.what.clone(),
        effects: if exact.native_tool {
            vec![text::RUNS_AS_YOU.into()]
        } else {
            Vec::new()
        },
        ..Words::default()
    };
    let words = p.words.as_ref().unwrap_or(&fallback);
    let mut effects = Vec::new();
    if let Some(environment) = &exact.environment {
        effects.push(line(environment));
    }
    if let Some(l) = &exact.launch {
        if let Some(o) = &l.opens {
            effects.push(line(&opens_line(l, o)));
        }
    }
    effects.extend(words.effects.iter().map(|e| line(e)));
    View {
        title: line(&words.title),
        facts: words
            .facts
            .iter()
            .map(|f| line(f))
            .collect::<Vec<_>>()
            .join(" · "),
        summary: line(&words.summary),
        callout: words.callout.as_ref().map(|c| Callout {
            tone: c.tone,
            text: line(&c.text),
        }),
        effects,
        details: details(exact, words),
    }
}

fn opens_line(l: &ExactLaunch, o: &ExactOpen) -> String {
    #[cfg(target_os = "linux")]
    {
        format!(
            "Opens the file {} ({}, inside {}) with {}.",
            o.file.canonical.display(),
            o.content_type,
            o.within.canonical.display(),
            l.executable.canonical.display()
        )
    }
    #[cfg(not(target_os = "linux"))]
    {
        open_os::review_line(
            &o.file.canonical,
            &o.content_type,
            &o.within.canonical,
            &l.executable.canonical,
        )
    }
}

fn details(exact: &ExactAction, words: &Words) -> Vec<(&'static str, String)> {
    let mut rows: Vec<(&'static str, String)> = Vec::new();
    let mut push = |label: &'static str, value: String| {
        if !value.is_empty() {
            rows.push((label, value));
        }
    };
    let executor = &exact.executor;
    push(
        text::ROW_ADD_ON,
        words
            .add_on
            .as_deref()
            .map(line)
            .unwrap_or_else(|| line(&executor.id)),
    );
    push(
        text::ROW_REQUEST,
        words.request.as_deref().map(line).unwrap_or_default(),
    );
    push(text::ROW_FROM, line(&executor.source));
    push(text::ROW_CHECKSUM, line(&executor.digest));
    if !executor.signer.is_empty() {
        push(text::ROW_SIGNED, line(&signed_by(&executor.signer)));
    }
    let files: Vec<String> = exact.files.iter().map(|f| path(&f.canonical)).collect();
    push(
        if words.program_file {
            text::ROW_PROGRAM
        } else {
            text::ROW_FILES
        },
        files.join("\n"),
    );
    let chain: Vec<String> = exact.chain.iter().map(|c| line(&c.id)).collect();
    push(text::ROW_ASKED_BY, chain.join(" → "));
    push(text::ROW_CAN_DO, lines(&words.can_do));
    push(text::ROW_USES, lines(&words.uses));
    push(text::ROW_JOBS, lines(&words.jobs));
    if let Some(l) = &exact.launch {
        push(text::ROW_STARTS, path(&l.executable.canonical));
        push(text::ROW_STARTS_CHECKSUM, line(&l.sha256));
        push(text::ROW_ARGUMENTS, lines(&l.argv));
        push(text::ROW_FOLDER, path(&l.cwd.canonical));
        if let Some(program) = &l.program {
            push(text::ROW_RUNS_IN_IT, path(&program.file.canonical));
        }
        if let Some(o) = &l.opens {
            push(
                text::ROW_OPENS,
                line(&format!(
                    "{} ({}, inside {})",
                    o.file.canonical.display(),
                    o.content_type,
                    o.within.canonical.display()
                )),
            );
        }
        push(text::ROW_THROUGH, line(&l.terminal_adapter.id));
        let environment: Vec<String> = l
            .environment_review
            .iter()
            .map(|(name, value)| match value {
                Some(v) => format!("{name}: {v}"),
                None => name.clone(),
            })
            .collect();
        push(text::ROW_ENVIRONMENT, lines(&environment));
        if words.secrets.is_empty() {
            let secrets: Vec<String> = l
                .secret_uses
                .iter()
                .map(|s| format!("{} for {}'s {}", s.reference, s.recipient, s.purpose))
                .collect();
            push(text::ROW_SECRETS, lines(&secrets));
        }
    }
    push(text::ROW_SECRETS, lines(&words.secrets));
    push(
        text::ROW_LIFETIME,
        words.lifetime.as_deref().map(line).unwrap_or_default(),
    );
    push(text::ROW_INPUT, lines(&words.input));
    rows
}

pub(crate) fn input_lines(input: &serde_json::Value) -> Vec<String> {
    let mut out = Vec::new();
    flatten(input, "", &mut out);
    out
}

fn scalar(v: &serde_json::Value) -> Option<String> {
    match v {
        serde_json::Value::Null => Some("none".into()),
        serde_json::Value::Bool(true) => Some("yes".into()),
        serde_json::Value::Bool(false) => Some("no".into()),
        serde_json::Value::Number(n) => Some(n.to_string()),
        serde_json::Value::String(s) => Some(s.clone()),
        _ => None,
    }
}

fn flatten(v: &serde_json::Value, key: &str, out: &mut Vec<String>) {
    let named = |value: String| {
        if key.is_empty() {
            value
        } else {
            format!("{key}: {value}")
        }
    };
    let nested = |k: &str| {
        if key.is_empty() {
            k.to_string()
        } else {
            format!("{key} {k}")
        }
    };
    match v {
        serde_json::Value::Object(map) => {
            for (k, child) in map {
                flatten(child, &nested(k), out);
            }
        }
        serde_json::Value::Array(items) => {
            if let Some(all) = items.iter().map(scalar).collect::<Option<Vec<_>>>() {
                if !all.is_empty() {
                    out.push(named(all.join(", ")));
                }
                return;
            }
            for (i, child) in items.iter().enumerate() {
                flatten(child, &nested(&(i + 1).to_string()), out);
            }
        }
        scalar_value => {
            if let Some(s) = scalar(scalar_value) {
                out.push(named(s));
            }
        }
    }
}
