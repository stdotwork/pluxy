use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};

const LOW_PERCENT: i64 = 10;
const REARM_PERCENT: i64 = 20;

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct Alert {
    pub kind: &'static str,
    pub title: String,
    pub body: String,
    pub page: &'static str,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
enum Level {
    Low,
    Out,
}

#[derive(Default)]
pub(crate) struct Seen {
    core: Option<String>,
    started: bool,
    limits: BTreeMap<String, Level>,
    needs: BTreeSet<String>,
    asking: BTreeSet<String>,
    failing: BTreeSet<String>,
}

pub(crate) struct Reading<'a> {
    pub core: &'a str,
    pub hidden: bool,
    pub glance: &'a Value,
    pub accounts: Option<&'a Value>,
    pub outages: Option<&'a Value>,
}

struct Named {
    id: String,
    title: String,
    body: String,
}

fn list<'a>(v: &'a Value, key: &str) -> impl Iterator<Item = &'a Value> {
    v.get(key).and_then(Value::as_array).into_iter().flatten()
}

fn text<'a>(v: &'a Value, key: &str) -> Option<&'a str> {
    v.get(key)?
        .as_str()
        .map(str::trim)
        .filter(|s| !s.is_empty())
}

pub(crate) struct Contributors {
    pub reporting: u64,
    pub grouped: u64,
    pub total: u64,
}

pub(crate) fn contributors(pool: &Value, limit: &Value) -> Contributors {
    Contributors {
        reporting: limit["reporting_accounts"].as_u64().unwrap_or_default(),
        grouped: limit["model_group_accounts"].as_u64().unwrap_or_default(),
        total: pool["accounts"].as_u64().unwrap_or_default(),
    }
}

fn signed_out(account: &Value) -> bool {
    account.get("disabled").and_then(Value::as_bool) != Some(true)
        && account
            .get("health")
            .and_then(|h| text(h, "state"))
            .is_some_and(|s| s == "needs_login")
}

pub(crate) fn account_name(account: &Value, label: &str, hidden: bool) -> String {
    let mut name = if hidden {
        crate::privacy::mask(label)
    } else {
        label.to_owned()
    };
    if account["source"] == "home" {
        name.push_str(" (from home)");
    }
    name
}

pub(crate) fn provider_name(glance: &Value, extension: &str) -> String {
    list(glance, "pools")
        .find(|p| text(p, "extension") == Some(extension))
        .and_then(|p| text(p, "title"))
        .map(str::to_string)
        .unwrap_or_else(|| {
            let name = extension.rsplit('/').next().unwrap_or(extension);
            let mut chars = name.chars();
            chars
                .next()
                .map(|c| c.to_uppercase().chain(chars).collect())
                .unwrap_or_default()
        })
}

fn news(before: &mut BTreeSet<String>, now: Vec<Named>) -> Vec<Named> {
    let ids = now.iter().map(|n| n.id.clone()).collect();
    let old = std::mem::replace(before, ids);
    now.into_iter().filter(|n| !old.contains(&n.id)).collect()
}

fn told(
    kind: &'static str,
    page: &'static str,
    new: Vec<Named>,
    many: impl Fn(usize) -> String,
) -> Option<Alert> {
    let (title, body) = match new.as_slice() {
        [] => return None,
        [one] => (one.title.clone(), one.body.clone()),
        several => (
            many(several.len()),
            several
                .iter()
                .map(|n| n.title.as_str())
                .collect::<Vec<_>>()
                .join("\n"),
        ),
    };
    Some(Alert {
        kind,
        title,
        body,
        page,
    })
}

impl Seen {
    pub(crate) fn read(&mut self, r: &Reading, clock: impl Fn(i64) -> String) -> Vec<Alert> {
        if self.core.as_deref() != Some(r.core) {
            *self = Seen {
                core: Some(r.core.to_string()),
                ..Seen::default()
            };
        }
        let quiet = !std::mem::replace(&mut self.started, true);
        let limits = self.limits(r.glance, &clock);
        let needs = r.accounts.map(|accounts| {
            let now = list(accounts, "accounts")
                .filter(|a| signed_out(a))
                .filter_map(|a| {
                    let name = text(a, "label").or_else(|| text(a, "name"))?;
                    let name = account_name(a, name, r.hidden);
                    let provider = provider_name(r.glance, text(a, "extension")?);
                    Some(Named {
                        id: text(a, "id")?.to_string(),
                        title: format!("{provider}: {name} is signed out"),
                        body: "Sign in again to keep using it.".into(),
                    })
                })
                .collect();
            news(&mut self.needs, now)
        });
        let failing = r.outages.map(|outages| {
            let now = list(outages, "outages")
                .filter_map(|o| {
                    let id = text(o, "provider")?;
                    let name = provider_name(r.glance, id);
                    Some(Named {
                        id: id.to_string(),
                        title: format!("{name} is not answering"),
                        body: "pluxy keeps trying. You can send its requests to another model."
                            .into(),
                    })
                })
                .collect();
            news(&mut self.failing, now)
        });
        let asking = news(
            &mut self.asking,
            list(r.glance, "link_requests")
                .filter_map(|q| {
                    let name = text(q, "name")
                        .filter(|_| !r.hidden)
                        .unwrap_or("A computer");
                    Some(Named {
                        id: text(q, "id")?.to_string(),
                        title: format!("{name} wants to link"),
                        body: "It would use your accounts. Open pluxy to allow or refuse it."
                            .into(),
                    })
                })
                .collect(),
        );
        let asking = told("asking", "#/devices", asking, |n| {
            format!("{n} computers want to link")
        });
        if quiet {
            return asking.into_iter().collect();
        }
        [
            told("quota", "#/accounts", limits, |n| {
                format!("{n} low quota readings")
            }),
            told("failing", "#/", failing.unwrap_or_default(), |n| {
                format!("{n} providers are not answering")
            }),
            told(
                "signed-out",
                "#/accounts?show=needs",
                needs.unwrap_or_default(),
                |n| format!("{n} accounts are signed out"),
            ),
            asking,
        ]
        .into_iter()
        .flatten()
        .collect()
    }

    fn limits(&mut self, glance: &Value, clock: &impl Fn(i64) -> String) -> Vec<Named> {
        let mut new = Vec::new();
        let mut now = BTreeMap::new();
        for pool in list(glance, "pools") {
            let (Some(extension), Some(title)) = (text(pool, "extension"), text(pool, "title"))
            else {
                continue;
            };
            for limit in list(pool, "limits") {
                let (Some(id), Some(left)) = (
                    text(limit, "id"),
                    limit.get("left_percent").and_then(Value::as_i64),
                ) else {
                    continue;
                };
                let key = format!("{extension} {id}");
                let before = self.limits.get(&key).copied();
                let level = match left {
                    i64::MIN..=0 => Some(Level::Out),
                    1..=LOW_PERCENT => Some(before.unwrap_or(Level::Low)),
                    _ if left < REARM_PERCENT => before,
                    _ => None,
                };
                if let Some(level) = level {
                    now.insert(key.clone(), level);
                }
                if level <= before {
                    continue;
                }
                let counts = contributors(pool, limit);
                let label = text(limit, "label").unwrap_or("quota limit");
                let group = match counts.grouped {
                    0 => "",
                    n if n == counts.reporting => " (lowest model group)",
                    _ => " (includes model groups)",
                };
                let left = left.max(0);
                let reading = match counts.reporting {
                    0 => format!("The latest reading shows {left}% left."),
                    1 => format!("1 account reports {left}% left."),
                    n => format!("{n} accounts report {left}% left on average."),
                };
                let resets = limit
                    .get("resets_at")
                    .and_then(Value::as_i64)
                    .filter(|t| *t > 0)
                    .map(|t| format!(" Next reset {}.", clock(t)))
                    .unwrap_or_default();
                new.push(Named {
                    id: key,
                    title: format!("{title} · {label}{group}"),
                    body: format!("{reading}{resets}"),
                });
            }
        }
        self.limits = now;
        new
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn glance(left: i64, asks: &[&str]) -> Value {
        json!({
            "needs_you": 0,
            "pools": [{"extension": "pluxy/claude", "title": "Claude", "accounts": 2,
                "limits": [{"id": "five_hour", "label": "5-hour limit", "reporting_accounts": 2, "left_percent": left, "resets_at": 60}]}],
            "link_requests": asks.iter().map(|n| json!({"id": n, "name": n})).collect::<Vec<_>>(),
        })
    }

    fn accounts(signed_out: &[&str]) -> Value {
        json!({"accounts": signed_out.iter().map(|n| json!({
            "id": n, "label": n, "extension": "pluxy/claude", "health": {"state": "needs_login"}
        })).collect::<Vec<_>>()})
    }

    fn read(
        seen: &mut Seen,
        glance: &Value,
        accounts: Option<&Value>,
        outages: Option<&Value>,
    ) -> Vec<String> {
        let reading = Reading {
            core: "a",
            hidden: false,
            glance,
            accounts,
            outages,
        };
        seen.read(&reading, |t| format!("at {t}"))
            .into_iter()
            .map(|a| format!("{} | {}", a.title, a.body))
            .collect()
    }

    #[test]
    fn what_was_already_so_when_the_app_opened_is_not_news() {
        let mut seen = Seen::default();
        let out = json!({"outages": [{"provider": "pluxy/claude"}]});
        assert!(read(
            &mut seen,
            &glance(3, &[]),
            Some(&accounts(&["Work"])),
            Some(&out)
        )
        .is_empty());
        assert!(read(
            &mut seen,
            &glance(3, &[]),
            Some(&accounts(&["Work"])),
            Some(&out)
        )
        .is_empty());
    }

    #[test]
    fn a_limit_is_told_when_nearly_out_and_when_out_and_again_only_after_it_reset() {
        let mut seen = Seen::default();
        let mut told = |left| read(&mut seen, &glance(left, &[]), None, None);
        assert!(told(40).is_empty());
        assert_eq!(
            told(9),
            ["Claude · 5-hour limit | 2 accounts report 9% left on average. Next reset at 60."]
        );
        assert!(told(12).is_empty());
        assert!(told(8).is_empty());
        assert_eq!(
            told(0),
            ["Claude · 5-hour limit | 2 accounts report 0% left on average. Next reset at 60."]
        );
        assert!(told(1).is_empty());
        assert!(told(100).is_empty());
        assert_eq!(told(5).len(), 1);
    }

    #[test]
    fn a_quota_alert_describes_only_the_readings_it_has() {
        let alert = |total, reports, groups| {
            let mut seen = Seen::default();
            let mut data = glance(45, &[]);
            let pool = &mut data["pools"][0];
            pool["accounts"] = json!(total);
            let limit = &mut pool["limits"][0];
            limit["id"] = json!("window_18000");
            if reports > 0 {
                limit["reporting_accounts"] = json!(reports);
            } else {
                limit.as_object_mut().unwrap().remove("reporting_accounts");
            }
            if groups > 0 {
                limit["model_group_accounts"] = json!(groups);
            }
            read(&mut seen, &data, None, None);
            data["pools"][0]["limits"][0]["left_percent"] = json!(0);
            read(&mut seen, &data, None, None)
        };
        let one = ["Claude · 5-hour limit | 1 account reports 0% left. Next reset at 60."];
        assert_eq!(alert(1, 1, 0), one);
        assert_eq!(alert(2, 1, 0), one);
        assert_eq!(
            alert(2, 0, 0),
            ["Claude · 5-hour limit | The latest reading shows 0% left. Next reset at 60."]
        );
        assert_eq!(
            alert(2, 2, 1),
            ["Claude · 5-hour limit (includes model groups) | 2 accounts report 0% left on average. Next reset at 60."]
        );
        assert_eq!(
            alert(1, 1, 1),
            ["Claude · 5-hour limit (lowest model group) | 1 account reports 0% left. Next reset at 60."]
        );
    }

    #[test]
    fn sign_ins_that_end_together_are_one_message() {
        let mut seen = Seen::default();
        read(&mut seen, &glance(50, &[]), Some(&accounts(&[])), None);
        assert_eq!(
            read(
                &mut seen,
                &glance(50, &[]),
                Some(&accounts(&["Work"])),
                None
            ),
            ["Claude: Work is signed out | Sign in again to keep using it."]
        );
        assert_eq!(
            read(
                &mut seen,
                &glance(50, &[]),
                Some(&accounts(&["Work", "Home", "Lab"])),
                None
            ),
            ["2 accounts are signed out | Claude: Home is signed out\nClaude: Lab is signed out"]
        );
    }

    #[test]
    fn a_reading_that_failed_forgets_nothing() {
        let mut seen = Seen::default();
        read(
            &mut seen,
            &glance(50, &[]),
            Some(&accounts(&["Work"])),
            None,
        );
        assert!(read(&mut seen, &glance(50, &[]), None, None).is_empty());
        assert!(read(
            &mut seen,
            &glance(50, &[]),
            Some(&accounts(&["Work"])),
            None
        )
        .is_empty());
    }

    #[test]
    fn a_computer_that_already_waits_is_told_at_once_and_only_once() {
        let mut seen = Seen::default();
        assert_eq!(read(&mut seen, &glance(50, &["mini"]), None, None).len(), 1);
        assert!(read(&mut seen, &glance(50, &["mini"]), None, None).is_empty());
    }

    #[test]
    fn a_provider_that_stops_answering_is_told_and_another_core_starts_afresh() {
        let mut seen = Seen::default();
        let out = json!({"outages": [{"provider": "pluxy/claude"}]});
        read(
            &mut seen,
            &glance(50, &[]),
            None,
            Some(&json!({"outages": []})),
        );
        assert_eq!(read(&mut seen, &glance(50, &[]), None, Some(&out)).len(), 1);
        let other = Reading {
            core: "b",
            hidden: false,
            glance: &glance(2, &[]),
            accounts: None,
            outages: Some(&out),
        };
        assert!(seen.read(&other, |_| String::new()).is_empty());
    }

    #[test]
    fn the_message_that_waits_for_an_answer_comes_last_where_desktops_keep_the_newest() {
        let mut seen = Seen::default();
        read(&mut seen, &glance(50, &[]), Some(&accounts(&[])), None);
        let told = read(
            &mut seen,
            &glance(5, &["mini"]),
            Some(&accounts(&["Work"])),
            None,
        );
        assert_eq!(told.len(), 3);
        assert!(told[2].starts_with("mini wants to link"), "{told:?}");
    }

    #[test]
    fn a_signed_out_account_and_link_request_do_not_reveal_hidden_names() {
        let mut seen = Seen::default();
        read(&mut seen, &glance(50, &[]), Some(&accounts(&[])), None);
        let mut signed_out = accounts(&["Office", "Office"]);
        signed_out["accounts"][1]["id"] = json!("shared");
        signed_out["accounts"][1]["source"] = json!("home");
        let reading = Reading {
            core: "a",
            hidden: true,
            glance: &glance(50, &["Studio"]),
            accounts: Some(&signed_out),
            outages: None,
        };
        let alerts = seen.read(&reading, |_| String::new());
        assert_eq!(alerts.len(), 2);
        assert_eq!(alerts[0].title, "2 accounts are signed out");
        assert_eq!(
            alerts[0].body,
            "Claude: O***e is signed out\nClaude: O***e (from home) is signed out"
        );
        assert_eq!(alerts[1].title, "A computer wants to link");
    }
}
