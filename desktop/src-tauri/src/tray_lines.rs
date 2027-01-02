use serde_json::Value;

const MAX_POOLS: usize = 4;
const MAX_PIECES: usize = 4;
const MAX_LINE: usize = 60;
pub(crate) const MAX_TOOLTIP: usize = 127;

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(crate) struct Live {
    pub needs_you: Option<u64>,
    pub asking: Option<String>,
    pub pools: Vec<String>,
    pub pieces: Vec<String>,
}

impl Live {
    pub(crate) fn read(glance: Option<&Value>, pieces: Option<&Value>, hidden: bool) -> Live {
        Live {
            needs_you: glance.and_then(|g| g.get("needs_you")?.as_u64()),
            asking: glance
                .and_then(|g| g.get("link_requests")?.as_array())
                .and_then(|a| asking_line(a, hidden)),
            pools: glance
                .and_then(|g| g.get("pools")?.as_array())
                .into_iter()
                .flatten()
                .filter_map(pool_line)
                .take(MAX_POOLS)
                .collect(),
            pieces: pieces
                .and_then(|p| p.get("pieces")?.as_array())
                .into_iter()
                .flatten()
                .filter_map(piece_line)
                .take(MAX_PIECES)
                .collect(),
        }
    }

    pub(crate) fn needs_line(&self) -> Option<String> {
        let quiet = self.needs_you == Some(0) && self.asking.is_some();
        self.needs_you.filter(|_| !quiet).map(|n| match n {
            0 => "Nothing needs you".into(),
            1 => "1 account needs you".into(),
            n => format!("{n} accounts need you"),
        })
    }

    pub(crate) fn lines(&self) -> Vec<String> {
        self.needs_line()
            .into_iter()
            .chain(self.asking.clone())
            .chain(self.pools.iter().cloned())
            .chain(self.pieces.iter().cloned())
            .collect()
    }
}

fn one_line(s: &str) -> String {
    let s: String = s
        .chars()
        .map(|c| if c.is_control() { ' ' } else { c })
        .collect();
    let s = s.trim();
    if s.chars().count() <= MAX_LINE {
        return s.to_string();
    }
    let mut cut: String = s.chars().take(MAX_LINE - 1).collect();
    cut.push('…');
    cut
}

fn asking_line(requests: &[Value], hidden: bool) -> Option<String> {
    match requests {
        [] => None,
        [one] => {
            let name = one
                .get("name")
                .and_then(Value::as_str)
                .filter(|_| !hidden)
                .map(str::trim);
            let name = name.filter(|n| !n.is_empty()).unwrap_or("A computer");
            Some(one_line(&format!("{name} wants to link")))
        }
        many => Some(format!("{} computers want to link", many.len())),
    }
}

fn pool_line(pool: &Value) -> Option<String> {
    let title = pool.get("title")?.as_str()?;
    let limit = pool.get("limits")?.as_array()?.first()?;
    let left = limit.get("left_percent")?.as_i64()?.clamp(0, 100);
    let label = limit
        .get("label")
        .and_then(Value::as_str)
        .filter(|l| !l.trim().is_empty())
        .or_else(|| limit.get("id")?.as_str())?;
    let counts = crate::alerts::contributors(pool, limit);
    let average = if counts.reporting > 1 { "avg " } else { "" };
    let (label, group) = if counts.grouped == 0 {
        (label, "")
    } else {
        let group = if counts.grouped == counts.reporting {
            ", lowest model group"
        } else {
            ", includes model groups"
        };
        (label.strip_suffix(" limit").unwrap_or(label), group)
    };
    let partial = if counts.reporting > 0 && counts.reporting < counts.total {
        let unit = if counts.grouped == 0 { " accounts" } else { "" };
        format!(", {} of {}{unit}", counts.reporting, counts.total)
    } else {
        String::new()
    };
    Some(one_line(&format!(
        "{title}: {average}{left}% left ({label}{group}{partial})"
    )))
}

fn number(v: f64) -> String {
    if v.fract() == 0.0 && v.abs() < 1e15 {
        format!("{}", v as i64)
    } else {
        format!("{v:.1}")
    }
}

fn piece_line(piece: &Value) -> Option<String> {
    if piece.get("shape")?.as_str()? != "stat" {
        return None;
    }
    let title = piece.get("title")?.as_str()?;
    let data = piece.get("data")?;
    let value = data.get("value")?.as_f64().filter(|v| v.is_finite())?;
    let unit = data
        .get("unit")
        .and_then(Value::as_str)
        .unwrap_or("")
        .trim();
    let value = match unit.chars().next() {
        None => number(value),
        Some(c) if c.is_alphanumeric() => format!("{} {unit}", number(value)),
        Some(_) => format!("{}{unit}", number(value)),
    };
    Some(one_line(&format!("{title}: {value}")))
}

pub(crate) fn tooltip(status: &str, live: &Live) -> String {
    let mut lines = vec![status.to_string()];
    lines.extend(live.needs_line().filter(|_| live.needs_you != Some(0)));
    lines.extend(live.asking.clone());
    lines.extend(live.pools.iter().cloned());
    let mut text = String::new();
    for line in lines {
        let next = if text.is_empty() {
            line
        } else {
            format!("{text}\n{line}")
        };
        if next.encode_utf16().count() > MAX_TOOLTIP {
            break;
        }
        text = next;
    }
    text
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn glance() -> Value {
        json!({
            "needs_you": 2,
            "pools": [
                {"extension": "pluxy/claude", "title": "Claude", "accounts": 3, "limits": [
                    {"id": "weekly", "label": "Weekly", "reporting_accounts": 3, "left_percent": 41, "resets_at": 1},
                    {"id": "five_hour", "label": "5 hours", "left_percent": 80}
                ]},
                {"extension": "pluxy/codex", "title": "Codex", "accounts": 1, "limits": [
                    {"id": "five_hour", "left_percent": 100}
                ]},
                {"extension": "x/empty", "title": "Empty", "accounts": 1, "limits": []}
            ]
        })
    }

    #[test]
    fn the_glance_becomes_a_needs_line_and_the_tightest_limit_of_each_pool() {
        let live = Live::read(Some(&glance()), None, false);
        assert_eq!(
            live.lines(),
            [
                "2 accounts need you",
                "Claude: avg 41% left (Weekly)",
                "Codex: 100% left (five_hour)"
            ]
        );
    }

    #[test]
    fn the_limit_identifies_its_own_contributors() {
        let mut pool = json!({"title":"Custom","accounts":3,
            "limits":[{"id":"window_18000","label":"5-hour limit","left_percent":27}]});
        assert_eq!(pool_line(&pool).unwrap(), "Custom: 27% left (5-hour limit)");
        pool["limits"][0]["reporting_accounts"] = json!(1);
        assert_eq!(
            pool_line(&pool).unwrap(),
            "Custom: 27% left (5-hour limit, 1 of 3 accounts)"
        );
        pool["limits"][0]["reporting_accounts"] = json!(3);
        pool["limits"][0]["model_group_accounts"] = json!(1);
        assert_eq!(
            pool_line(&pool).unwrap(),
            "Custom: avg 27% left (5-hour, includes model groups)"
        );
        pool["limits"][0]["model_group_accounts"] = json!(3);
        assert_eq!(
            pool_line(&pool).unwrap(),
            "Custom: avg 27% left (5-hour, lowest model group)"
        );
    }

    #[test]
    fn needs_you_reads_in_the_singular_and_when_nothing_does() {
        let at = |n| Live {
            needs_you: Some(n),
            ..Live::default()
        };
        assert_eq!(at(0).needs_line().unwrap(), "Nothing needs you");
        assert_eq!(at(1).needs_line().unwrap(), "1 account needs you");
        assert_eq!(at(12).needs_line().unwrap(), "12 accounts need you");
        assert_eq!(Live::default().needs_line(), None);
    }

    #[test]
    fn only_stat_pieces_with_a_value_become_tray_lines() {
        let pieces = json!({"pieces": [
            {"title": "Removed today", "shape": "stat", "data": {"value": 12, "label": "x"}},
            {"title": "Spend", "shape": "stat", "data": {"value": 3.25, "unit": "usd"}},
            {"title": "Cache", "shape": "stat", "data": {"value": 97, "unit": "%"}},
            {"title": "Broken", "shape": "stat", "error": {"code": "x", "message": "y"}},
            {"title": "Chart", "shape": "chart", "data": {"value": 1}}
        ]});
        assert_eq!(
            Live::read(None, Some(&pieces), false).pieces,
            ["Removed today: 12", "Spend: 3.2 usd", "Cache: 97%"]
        );
    }

    #[test]
    fn a_line_is_one_short_line() {
        let pieces = json!({"pieces": [
            {"title": format!("a\nb{}", "x".repeat(100)), "shape": "stat", "data": {"value": 1}}
        ]});
        let line = &Live::read(None, Some(&pieces), false).pieces[0];
        assert!(!line.contains('\n'));
        assert_eq!(line.chars().count(), MAX_LINE);
        assert!(line.ends_with('…'));
    }

    #[test]
    fn the_tooltip_carries_the_state_needs_and_pools_within_the_windows_limit() {
        let live = Live::read(Some(&glance()), None, false);
        assert_eq!(
            tooltip("pluxy: Running", &live),
            "pluxy: Running\n2 accounts need you\nClaude: avg 41% left (Weekly)\nCodex: 100% left (five_hour)"
        );
        let calm = Live {
            needs_you: Some(0),
            ..Live::default()
        };
        assert_eq!(tooltip("pluxy: Running", &calm), "pluxy: Running");
        let many = Live {
            pools: vec!["y".repeat(50); 4],
            ..Live::default()
        };
        assert!(tooltip("pluxy: Running", &many).encode_utf16().count() <= MAX_TOOLTIP);
    }
}
