use super::*;

#[cfg(any(target_os = "linux", test))]
const MIDDLE_SCROLL_AFTER: usize = 600;
const PATH_IN_WORDS: usize = 160;
const OPERATION_INPUT: &str = ". Input: ";
const EMPTY_TEXT: &str = "(empty text)";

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
        if let Some(c) = &self.callout {
            parts.push(&c.text);
        }
        parts.extend(self.facts.iter());
        if !self.summary.is_empty() {
            parts.push(&self.summary);
        }
        parts.extend(self.effects.iter());
        parts
            .into_iter()
            .map(|p| line(p))
            .collect::<Vec<_>>()
            .join("\n")
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Part {
    Title,
    Callout,
    Facts,
    Summary,
    Effects,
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
    #[cfg(any(target_os = "linux", test))]
    pub(crate) fn layout(&self) -> Vec<(Part, bool)> {
        let middle =
            self.facts.chars().count() + self.summary.chars().count() > MIDDLE_SCROLL_AFTER;
        [
            Part::Title,
            Part::Callout,
            Part::Facts,
            Part::Summary,
            Part::Effects,
        ]
        .into_iter()
        .filter(|p| !self.part(*p).is_empty())
        .map(|p| (p, middle && matches!(p, Part::Facts | Part::Summary)))
        .collect()
    }

    pub(crate) fn part(&self, part: Part) -> String {
        match part {
            Part::Title => self.title.clone(),
            Part::Callout => self
                .callout
                .as_ref()
                .map(|c| c.text.clone())
                .unwrap_or_default(),
            Part::Facts => self.facts.clone(),
            Part::Summary => self.summary.clone(),
            Part::Effects if self.effects.is_empty() => String::new(),
            Part::Effects => {
                let bullets: Vec<String> = self.effects.iter().map(|e| format!("• {e}")).collect();
                format!("{}\n{}", text::GO_AHEAD, bullets.join("\n"))
            }
        }
    }

    fn joined(&self, parts: &[Part]) -> String {
        parts
            .iter()
            .map(|p| self.part(*p))
            .filter(|s| !s.is_empty())
            .collect::<Vec<_>>()
            .join("\n\n")
    }

    #[cfg(test)]
    pub(crate) fn words(&self) -> String {
        let parts: Vec<Part> = self.layout().into_iter().map(|(p, _)| p).collect();
        self.joined(&parts)
    }

    #[cfg_attr(all(target_os = "linux", not(test)), allow(dead_code))]
    pub(crate) fn warning_words(&self) -> String {
        self.joined(&[Part::Title, Part::Callout, Part::Effects])
    }

    #[cfg_attr(all(target_os = "linux", not(test)), allow(dead_code))]
    pub(crate) fn review_text(&self) -> Option<String> {
        let mut parts = vec![self.joined(&[Part::Facts, Part::Summary])];
        if let Some(details) = self.details_text() {
            parts.push(format!("{}\n{details}", text::DETAILS));
        }
        let parts: Vec<String> = parts.into_iter().filter(|p| !p.is_empty()).collect();
        (!parts.is_empty()).then(|| parts.join("\n\n"))
    }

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

fn shown(p: &Path) -> String {
    #[cfg(windows)]
    return open_os::shown(p);
    #[cfg(not(windows))]
    p.display().to_string()
}

pub(super) fn path(p: &Path) -> String {
    line(&shown(p))
}

pub(crate) fn fits_in_words(p: &Path) -> bool {
    shown(p).chars().count() <= PATH_IN_WORDS
}

pub(crate) fn add_on_says(words: &str) -> String {
    if words.is_empty() {
        return String::new();
    }
    format!("The add-on says: \u{201c}{words}\u{201d}")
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
    of(&p.exact, p.words.as_ref())
}

pub(super) fn remembered(exact: &ExactAction) -> String {
    let view = of(exact, None);
    let mut parts = vec![view.summary.clone()];
    parts.extend(view.effects.iter().map(|e| format!("• {e}")));
    let mut text = parts.join("\n");
    if let Some(details) = view.details_text() {
        text.push_str(&format!("\n\n{details}"));
    }
    text
}

fn fallback(exact: &ExactAction) -> Words {
    Words {
        title: text::GO_AHEAD_TITLE.into(),
        summary: exact.what.clone(),
        effects: if exact.native_tool {
            vec![text::RUNS_AS_YOU.into()]
        } else {
            Vec::new()
        },
        ..Words::default()
    }
}

#[cfg(test)]
pub(super) fn rows_of(exact: &ExactAction, words: Option<&Words>) -> Rows {
    let fallback = fallback(exact);
    details(exact, words.unwrap_or(&fallback), words.is_none())
}

fn of(exact: &ExactAction, words: Option<&Words>) -> View {
    let fallback = fallback(exact);
    let what_is_summary = words.is_none();
    let words = words.unwrap_or(&fallback);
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
        details: details(exact, words, what_is_summary).rows,
    }
}

fn opens_line(l: &ExactLaunch, o: &ExactOpen) -> String {
    if ![
        &o.file.canonical,
        &o.within.canonical,
        &l.executable.canonical,
    ]
    .into_iter()
    .all(|p| fits_in_words(p))
    {
        return text::OPENS_SHOWN.into();
    }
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

#[derive(Default)]
pub(super) struct Rows {
    pub(super) rows: Vec<(&'static str, String)>,
    pub(super) claims: Vec<(String, Option<usize>)>,
}

impl Rows {
    fn push(&mut self, label: &'static str, value: String, paths: &[String]) {
        if value.is_empty() {
            return;
        }
        let row = self.rows.len();
        self.rows.push((label, value));
        self.claims
            .extend(paths.iter().map(|p| (p.clone(), Some(row))));
    }

    fn shown_in_words(&mut self, path: &str) {
        self.claims.push((path.into(), None));
    }

    fn claimed(&self, path: &str) -> bool {
        self.claims.iter().any(|(p, _)| p == path)
    }
}

fn at(path: &str) -> Vec<String> {
    vec![path.to_string()]
}

fn details(exact: &ExactAction, words: &Words, what_is_summary: bool) -> Rows {
    let mut d = Rows::default();
    let executor = &exact.executor;
    match words.add_on.as_deref() {
        Some(add_on) => d.push(text::ROW_ADD_ON, line(add_on), &[]),
        None => d.push(text::ROW_ADD_ON, line(&executor.id), &at("executor.id")),
    }
    d.push(
        text::ROW_REQUEST,
        words.request.as_deref().map(line).unwrap_or_default(),
        &[],
    );
    d.push(
        text::ROW_FROM,
        line(&executor.source),
        &at("executor.source"),
    );
    d.push(
        text::ROW_CHECKSUM,
        line(&executor.digest),
        &at("executor.digest"),
    );
    match executor.signer.as_str() {
        "" => {}
        text::BUNDLED_SIGNER => d.push(text::ROW_COMES_WITH, text::THIS_COPY.into(), &[]),
        "unsigned" => d.push(text::ROW_SIGNED, "no one".into(), &[]),
        signer => match signer.strip_prefix("none: ") {
            Some(why) => d.push(text::ROW_SIGNED, line(&format!("no one: {why}")), &[]),
            None => d.push(text::ROW_SIGNED, line(signer), &at("executor.signer")),
        },
    }
    let files: Vec<String> = exact.files.iter().map(|f| path(&f.canonical)).collect();
    d.push(
        if words.program_file {
            text::ROW_PROGRAM
        } else {
            text::ROW_FILES
        },
        files.join("\n"),
        &(0..exact.files.len())
            .map(|i| format!("files[{i}].canonical"))
            .collect::<Vec<_>>(),
    );
    let chain: Vec<String> = exact.chain.iter().map(|c| line(&c.id)).collect();
    d.push(
        text::ROW_ASKED_BY,
        chain.join(" → "),
        &(0..exact.chain.len())
            .map(|i| format!("chain[{i}].id"))
            .collect::<Vec<_>>(),
    );
    d.push(text::ROW_CAN_DO, lines(&words.can_do), &[]);
    d.push(text::ROW_USES, lines(&words.uses), &[]);
    d.push(text::ROW_JOBS, lines(&words.jobs), &[]);
    if let Some(l) = &exact.launch {
        d.push(
            text::ROW_STARTS,
            path(&l.executable.canonical),
            &at("launch.executable.canonical"),
        );
        d.push(
            text::ROW_ITS_CHECKSUM,
            line(&l.sha256),
            &at("launch.sha256"),
        );
        d.push(
            text::ROW_ARGUMENTS,
            lines(
                &l.argv
                    .iter()
                    .map(|a| {
                        if a.is_empty() {
                            EMPTY_TEXT.into()
                        } else {
                            a.clone()
                        }
                    })
                    .collect::<Vec<_>>(),
            ),
            &(0..l.argv.len())
                .map(|i| format!("launch.argv[{i}]"))
                .collect::<Vec<_>>(),
        );
        d.push(
            text::ROW_FOLDER,
            path(&l.cwd.canonical),
            &at("launch.cwd.canonical"),
        );
        if let Some(program) = &l.program {
            d.push(
                text::ROW_RUNS_IN_IT,
                path(&program.file.canonical),
                &at("launch.program.file.canonical"),
            );
            d.push(
                text::ROW_ITS_CHECKSUM,
                line(&program.sha256),
                &at("launch.program.sha256"),
            );
        }
        if let Some(o) = &l.opens {
            d.push(
                text::ROW_OPENS,
                line(&format!(
                    "{} ({}, inside {})",
                    o.file.canonical.display(),
                    o.content_type,
                    o.within.canonical.display()
                )),
                &[
                    "launch.opens.file.canonical".into(),
                    "launch.opens.content_type".into(),
                    "launch.opens.within.canonical".into(),
                ],
            );
        }
        d.push(
            text::ROW_THROUGH,
            line(&l.terminal_adapter.id),
            &at("launch.terminal_adapter.id"),
        );
        let environment: Vec<String> = l
            .environment_review
            .iter()
            .map(|(name, value)| match value {
                Some(v) => format!("{name}: {v}"),
                None => name.clone(),
            })
            .collect();
        d.push(
            text::ROW_ENVIRONMENT,
            lines(&environment),
            &l.environment_review
                .iter()
                .enumerate()
                .flat_map(|(i, (_, value))| {
                    let name = format!("launch.environment_review[{i}][0]");
                    let value = value
                        .as_ref()
                        .map(|_| format!("launch.environment_review[{i}][1]"));
                    std::iter::once(name).chain(value)
                })
                .collect::<Vec<_>>(),
        );
        if words.secrets.is_empty() {
            let secrets: Vec<String> = l
                .secret_uses
                .iter()
                .map(|s| format!("{} for {}'s {}", s.reference, s.recipient, s.purpose))
                .collect();
            d.push(
                text::ROW_SECRETS,
                lines(&secrets),
                &(0..l.secret_uses.len())
                    .flat_map(|i| {
                        ["reference", "recipient", "purpose"]
                            .map(|f| format!("launch.secret_uses[{i}].{f}"))
                    })
                    .collect::<Vec<_>>(),
            );
        }
    }
    d.push(text::ROW_SECRETS, lines(&words.secrets), &[]);
    d.push(
        text::ROW_LIFETIME,
        words.lifetime.as_deref().map(line).unwrap_or_default(),
        &[],
    );
    d.push(text::ROW_INPUT, lines(&words.input), &[]);
    if exact.environment.is_some() {
        d.shown_in_words("environment");
    }
    if what_is_summary || words.request.is_some() {
        d.shown_in_words("what");
    }
    let rest: Vec<String> = leaves(&serde_json::to_value(exact).unwrap_or_default())
        .into_iter()
        .filter(|(p, _)| !d.claimed(p))
        .map(|(p, v)| line(&format!("{p}: {v}")))
        .collect();
    let rest = rest.join("\n");
    d.push(text::ROW_EXACT, rest, &[]);
    d
}

pub(crate) fn operation_what(
    request: &str,
    input: &str,
    secrets: &[String],
    lifetime: Option<&str>,
) -> String {
    let mut what = format!("{request}{OPERATION_INPUT}{input}");
    if !secrets.is_empty() {
        what.push_str(&format!(" Secrets: {}.", secrets.join("; ")));
    }
    if let Some(l) = lifetime {
        what.push_str(&format!(" Lifetime: {l}"));
    }
    what
}

#[cfg(test)]
pub(super) fn operation_shown(words: &Words, what: &str, shown: &str) -> bool {
    let request = words.request.as_deref().unwrap_or_default();
    let head = format!("{request}{OPERATION_INPUT}");
    let tail = operation_what("", "", &words.secrets, words.lifetime.as_deref());
    let tail = &tail[OPERATION_INPUT.len()..];
    let Some(input) = what
        .strip_prefix(&head)
        .and_then(|rest| rest.strip_suffix(tail))
    else {
        return false;
    };
    serde_json::from_str::<serde_json::Value>(input).is_ok_and(|v| input_lines(&v) == words.input)
        && std::iter::once(request)
            .chain(words.input.iter().map(String::as_str))
            .chain(words.secrets.iter().map(String::as_str))
            .chain(words.lifetime.as_deref())
            .all(|s| shown.contains(&line(s)))
}

pub(crate) fn input_lines(input: &serde_json::Value) -> Vec<String> {
    leaves(input)
        .into_iter()
        .map(|(p, v)| if p.is_empty() { v } else { format!("{p}: {v}") })
        .collect()
}

pub(super) fn leaves(v: &serde_json::Value) -> Vec<(String, String)> {
    let mut out = Vec::new();
    flatten(v, String::new(), &mut out);
    out
}

fn key(k: &str) -> String {
    let plain = !k.is_empty()
        && !k.chars().any(|c| {
            c.is_whitespace() || matches!(c, '.' | '[' | ']' | ':' | '\u{201c}' | '\u{201d}')
        });
    if plain {
        k.to_string()
    } else {
        format!("\u{201c}{k}\u{201d}")
    }
}

fn flatten(v: &serde_json::Value, at: String, out: &mut Vec<(String, String)>) {
    use serde_json::Value;
    match v {
        Value::Object(map) if map.is_empty() => out.push((at, "(empty)".into())),
        Value::Object(map) => {
            for (k, child) in map {
                let nested = if at.is_empty() {
                    key(k)
                } else {
                    format!("{at}.{}", key(k))
                };
                flatten(child, nested, out);
            }
        }
        Value::Array(items) if items.is_empty() => out.push((at, "(empty list)".into())),
        Value::Array(items) => {
            for (i, child) in items.iter().enumerate() {
                flatten(child, format!("{at}[{i}]"), out);
            }
        }
        Value::Null => out.push((at, "none".into())),
        Value::Bool(b) => out.push((at, b.to_string())),
        Value::Number(n) => out.push((at, n.to_string())),
        Value::String(s) if s.is_empty() => out.push((at, EMPTY_TEXT.into())),
        Value::String(s) => out.push((at, s.clone())),
    }
}
