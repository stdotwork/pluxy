use crate::conn::{Caller, Shared};
use crate::program::CallError;
use crate::spawn::{Given, Values};
use crate::vault::{ClientKey, CoreTarget, Vault};
use crate::App;
use serde_json::{json, Value};
use std::sync::atomic::Ordering;
use tauri::{AppHandle, Manager};

const ENTRY: &str = "pluxy client key";

fn masked(key: &str) -> String {
    let c: Vec<char> = key.chars().collect();
    if c.len() < 8 {
        return "*".repeat(10);
    }
    format!(
        "{}{}{}",
        c[..2].iter().collect::<String>(),
        "*".repeat(6),
        c[c.len() - 2..].iter().collect::<String>()
    )
}

fn usable(key: &str) -> bool {
    !key.is_empty() && key.len() <= 1024 && key.bytes().all(|b| b.is_ascii_graphic())
}

fn check(app: &AppHandle, label: &str, client: &str) -> Result<(), String> {
    Vault::check_label(label)?;
    let native = app
        .state::<App>()
        .device
        .lock()
        .unwrap()
        .get(client)
        .is_some_and(|p| p.active.tier == "native");
    if !native {
        return Err(format!("{client} is not a native tool on this device"));
    }
    Ok(())
}

fn view(id: String, label: &str, binding: &ClientKey) -> Value {
    json!({"id": id, "label": label, "client_key": binding})
}

#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Pinned {
    target: Option<CoreTarget>,
    pub(crate) revision: u64,
    signed_in: bool,
}

impl Pinned {
    fn of(c: &crate::conn::Connection) -> Pinned {
        Pinned {
            target: c.target(),
            revision: c.revision(),
            signed_in: c.signed_in(),
        }
    }
}

fn unchanged(before: &Pinned, now: &Pinned) -> bool {
    now.target.is_some()
        && now.target == before.target
        && now.revision == before.revision
        && now.signed_in
}

pub(crate) fn connected(app: &AppHandle) -> Result<(Pinned, CoreTarget), String> {
    let st = app.state::<App>();
    let c = st.conn.grab();
    let pin = Pinned::of(&c);
    let target = pin
        .target
        .clone()
        .ok_or("the app is not connected to a core")?;
    if !pin.signed_in {
        return Err("not signed in".into());
    }
    Ok((pin, target))
}

pub(crate) fn fresh(
    app: &AppHandle,
    pin: &Pinned,
    again: &str,
) -> Result<crate::conn::Caller, String> {
    let st = app.state::<App>();
    let c = st.conn.grab();
    if !unchanged(pin, &Pinned::of(&c)) {
        return Err(format!("The connection changed. {again}"));
    }
    Ok(c.caller())
}

fn usable_id(id: &str) -> bool {
    !id.is_empty()
        && id.len() <= 64
        && id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
}

fn from_reply(
    body: &Value,
    target: CoreTarget,
    client: &str,
) -> Result<(String, ClientKey), String> {
    let Some(value) = body["value"].as_str().filter(|k| usable(k)) else {
        return Err("core's reply holds no usable client key".into());
    };
    let Some(id) = body["key"]["id"].as_str().filter(|i| usable_id(i)) else {
        return Err(format!(
            "core's reply names no usable ID for its new client key, so the app did not keep it; delete the key {} in the core's Tools",
            masked(value)
        ));
    };
    Ok((
        value.to_string(),
        ClientKey {
            core: target,
            key_id: Some(id.to_string()),
            masked: masked(value),
            client: client.into(),
        },
    ))
}

fn not_kept(e: &str, binding: &ClientKey, undone: bool) -> String {
    if undone {
        return format!("the client key could not be kept ({e}), so it was deleted on core again");
    }
    format!(
        "the client key could not be kept ({e}), and deleting it on core failed: delete the key {} (ID {}) in the core's Tools",
        binding.masked,
        binding.key_id.as_deref().unwrap_or("unknown")
    )
}

const CORE_MAX_LABEL: usize = 64;

fn core_label(label: &str) -> Result<(), String> {
    let t = label.trim();
    if t.chars().count() > CORE_MAX_LABEL
        || t.chars()
            .any(|c| c.is_control() || c == '\u{2028}' || c == '\u{2029}')
    {
        return Err(format!(
            "pluxy names a client key only with one line of at most {CORE_MAX_LABEL} characters"
        ));
    }
    Ok(())
}

fn make_key(caller: &Caller, label: &str) -> Result<Value, String> {
    let r = caller.call("POST", "/client-keys", Some(&json!({ "label": label })));
    if r.status != 201 {
        let why = r
            .error
            .map(|e| e.message)
            .unwrap_or_else(|| format!("core answered {}", r.status));
        return Err(format!("core did not make a client key: {why}"));
    }
    Ok(r.body.unwrap_or_default())
}

pub fn capture(app: &AppHandle, label: &str, client: &str) -> Result<Value, String> {
    let label = label.trim();
    check(app, label, client)?;
    core_label(label)?;
    let st = app.state::<App>();
    st.vault.can_add()?;
    let (pin, target) = connected(app)?;
    let caller = fresh(app, &pin, "Capture the key again.")?;
    let made = make_key(&caller, label)?;
    let (value, binding) = from_reply(&made, target, client)?;
    match st.vault.add_client_key(label, &value, binding.clone()) {
        Ok(secret) => Ok(view(secret, label, &binding)),
        Err(e) => {
            let path = format!("/client-keys/{}", binding.key_id.as_deref().unwrap_or(""));
            let undone = caller.call("DELETE", &path, None).status == 204;
            Err(not_kept(&e, &binding, undone))
        }
    }
}

pub fn enter(app: &AppHandle, label: &str, client: &str) -> Result<Value, String> {
    check(app, label, client)?;
    let (pin, target) = connected(app)?;
    let origin = target.origin.clone();
    let st = app.state::<App>();
    if st.key_entry_open.swap(true, Ordering::SeqCst) {
        return Err("native key entry is already open".into());
    }
    struct Open<'a>(&'a std::sync::atomic::AtomicBool);
    impl Drop for Open<'_> {
        fn drop(&mut self) {
            self.0.store(false, Ordering::SeqCst);
        }
    }
    let open = Open(&st.key_entry_open);
    let input = crate::key_entry::request_as(
        app,
        ENTRY,
        format!(
            "An existing client key of the pluxy at {origin} for {client}, to keep in this device's vault as \"{label}\". {client} gets it only after you confirm each use."
        ),
        false,
        false,
    );
    drop(open);
    let input = match input {
        Ok(Some(input)) => input,
        Ok(None) => return Err("cancelled".into()),
        Err(e) => return Err(e.into()),
    };
    let key = input.key.as_str();
    let caller = fresh(app, &pin, "Enter the key again.")?;
    match caller.client_key_status(key)? {
        200 => {}
        401 | 403 => {
            return Err(format!(
                "the core at {origin} does not accept this key as a client key"
            ))
        }
        s => return Err(format!("the core at {origin} answered {s}")),
    }
    let mask = masked(key);
    let listed = caller.call("GET", "/client-keys", None);
    let ids: Vec<&str> = listed
        .body
        .as_ref()
        .and_then(|b| b["keys"].as_array())
        .into_iter()
        .flatten()
        .filter(|k| k["masked"] == mask.as_str())
        .filter_map(|k| k["id"].as_str())
        .collect();
    let binding = ClientKey {
        core: target,
        key_id: match ids.as_slice() {
            [id] if usable_id(id) => Some(id.to_string()),
            _ => None,
        },
        masked: mask,
        client: client.into(),
    };
    let secret = st.vault.add_client_key(label, key, binding.clone())?;
    Ok(view(secret, label, &binding))
}

fn refuse(message: String) -> CallError {
    CallError {
        code: "permission".into(),
        message,
        unknown: false,
    }
}

fn binding_of(vault: &Vault, secret: &str, label: &str) -> Result<Option<ClientKey>, CallError> {
    vault
        .secret(secret)
        .map(|s| s.client_key)
        .ok_or_else(|| refuse(format!("the secret \"{label}\" was removed from the vault")))
}

pub fn admit(
    app: &AppHandle,
    secret: &str,
    label: &str,
    recipient: &str,
    window: bool,
    deliver: bool,
) -> Result<(), CallError> {
    let st = app.state::<App>();
    admitted(
        &st.conn,
        &st.vault,
        (secret, label, recipient),
        window,
        deliver,
        |caller, key| caller.client_key_status(key),
    )
    .map(|_| ())
}

fn admitted(
    conn: &Shared,
    vault: &Vault,
    (secret, label, recipient): (&str, &str, &str),
    window: bool,
    deliver: bool,
    status: impl FnOnce(&Caller, &str) -> Result<u16, String>,
) -> Result<Option<u64>, CallError> {
    let Some(binding) = binding_of(vault, secret, label)? else {
        return Ok(None);
    };
    if (window || deliver) && recipient != binding.client {
        return Err(refuse(format!(
            "\"{label}\" is a client key for {}; {recipient} cannot get it",
            binding.client
        )));
    }
    let origin = &binding.core.origin;
    let (now, revision, caller) = {
        let c = conn.grab();
        (c.target(), c.revision(), c.caller())
    };
    if now.as_ref() != Some(&binding.core) {
        return Err(refuse(format!(
            "\"{label}\" is a client key of the core at {origin}, and the app is connected to another core now"
        )));
    }
    if !deliver {
        return Ok(None);
    }
    let value = vault
        .value(secret)
        .ok_or_else(|| refuse(format!("the secret \"{label}\" was removed from the vault")))?;
    let answer = status(&caller, &value);
    drop(caller);
    match answer {
        Ok(200) => {}
        Ok(401) => {
            return Err(refuse(format!(
                "the core at {origin} no longer accepts the client key \"{label}\": it was deleted there"
            )))
        }
        Ok(s) => {
            return Err(refuse(format!(
                "the core at {origin} refuses the client key \"{label}\" ({s})"
            )))
        }
        Err(e) => {
            return Err(CallError {
                code: "unavailable".into(),
                message: format!(
                    "whether the core at {origin} still accepts the client key \"{label}\" is not known: {e}"
                ),
                unknown: false,
            })
        }
    }
    let c = conn.grab();
    if c.revision() != revision || c.target().as_ref() != Some(&binding.core) {
        return Err(refuse(format!(
            "the app's connection changed while the core at {origin} was asked about the client key \"{label}\""
        )));
    }
    if vault.secret(secret).is_none() {
        return Err(refuse(format!(
            "the secret \"{label}\" was removed from the vault"
        )));
    }
    Ok(Some(revision))
}

pub fn launch_value(
    app: &AppHandle,
    secret: &str,
    recipient: &str,
) -> Result<(String, Option<u64>), String> {
    let st = app.state::<App>();
    let gone = || "a secret of the launch was removed from the vault".to_string();
    let label = st.vault.secret(secret).ok_or_else(gone)?.label;
    let revision = admitted(
        &st.conn,
        &st.vault,
        (secret, &label, recipient),
        false,
        true,
        |caller, key| caller.client_key_status(key),
    )
    .map_err(|e| e.message)?;
    Ok((st.vault.value(secret).ok_or_else(gone)?, revision))
}

fn still_given(conn: &Shared, vault: &Vault, given: &[Given]) -> Result<(), String> {
    let c = conn.grab();
    c.ensure_idle()?;
    if given
        .iter()
        .any(|(_, r)| r.is_some_and(|r| r != c.revision()))
    {
        return Err(
            "the app's connection changed after the launch's client keys were checked".into(),
        );
    }
    if given.iter().any(|(id, _)| vault.secret(id).is_none()) {
        return Err("a secret of the launch was removed from the vault".into());
    }
    Ok(())
}

pub struct Launches(pub AppHandle);

impl Values for Launches {
    fn value(&self, package: &str, id: &str) -> Result<(String, Option<u64>), String> {
        launch_value(&self.0, id, package)
    }

    fn still(&self, given: &[Given]) -> Result<(), String> {
        let st = self.0.state::<App>();
        still_given(&st.conn, &st.vault, given)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::conn::Mode;

    fn target(origin: &str) -> CoreTarget {
        CoreTarget {
            mode: Mode::Local,
            origin: origin.into(),
        }
    }

    #[test]
    fn a_changed_connection_is_refused_after_the_person_answers() {
        let before = Pinned {
            target: Some(target("http://127.0.0.1:8400")),
            revision: 3,
            signed_in: true,
        };
        assert!(unchanged(&before, &before.clone()));
        let signed_out = Pinned {
            signed_in: false,
            ..before.clone()
        };
        assert!(!unchanged(&before, &signed_out));
        let other_revision = Pinned {
            revision: 4,
            ..before.clone()
        };
        assert!(!unchanged(&before, &other_revision));
        let other_core = Pinned {
            target: Some(target("http://127.0.0.1:8401")),
            ..before.clone()
        };
        assert!(!unchanged(&before, &other_core));
        let mut managed = before.clone();
        managed.target.as_mut().unwrap().mode = Mode::Managed;
        assert!(unchanged(&managed, &managed));
        assert!(!unchanged(&before, &managed));
        assert!(!unchanged(&managed, &before));
        let gone = Pinned {
            target: None,
            ..before.clone()
        };
        assert!(!unchanged(&gone, &gone.clone()));
    }

    #[test]
    fn a_reply_is_masked_by_the_app_and_its_id_must_be_usable() {
        let key = "sk-ABCDEFGHIJKLMNOPQRSTUVWXYZ";
        let reply =
            |id: &str| json!({"value": key, "key": {"id": id, "masked": format!("{key}\u{7}")}});
        let (value, b) = from_reply(
            &reply("0123456789abcdef01234567"),
            target("http://c"),
            "pluxy/a",
        )
        .unwrap();
        assert_eq!(value, key);
        assert_eq!(b.masked, "sk******YZ");
        assert_eq!(b.key_id.as_deref(), Some("0123456789abcdef01234567"));
        assert_eq!(b.client, "pluxy/a");
        for bad in ["", "../status", "a/b", "a?b", "a b", "%2e", &"a".repeat(65)] {
            let e = from_reply(&reply(bad), target("http://c"), "pluxy/a").unwrap_err();
            assert!(e.contains("sk******YZ") && !e.contains(key), "{bad:?}: {e}");
        }
        assert!(from_reply(
            &json!({"value": "a b", "key": {"id": "x"}}),
            target("c"),
            "p"
        )
        .is_err());
    }

    #[test]
    fn a_new_key_is_asked_for_under_its_label() {
        let reply = json!({"key": {"id": "0123456789abcdef01234567", "masked": "sk******YZ",
            "label": "Claude Code"}, "value": "sk-ABCDEFGHIJKLMNOPQRSTUVWXYZ"});
        let answer = reply.clone();
        let (caller, seen) =
            crate::core_aliases::tests::core(move |method, path, _, _| match (method, path) {
                ("POST", "/client-keys") => (201, answer.clone()),
                _ => (
                    404,
                    json!({"error": {"code": "not_found", "message": "no such call"}}),
                ),
            });
        assert_eq!(make_key(&caller, "Claude Code").unwrap(), reply);
        assert_eq!(
            *seen.lock().unwrap(),
            [(
                "POST".to_string(),
                "/client-keys".to_string(),
                json!({"label": "Claude Code"})
            )]
        );
    }

    #[test]
    fn core_label_takes_what_core_s_check_label_takes() {
        for good in [
            "Claude Code",
            "  Codex  ",
            &"é".repeat(64),
            &format!(" {} ", "a".repeat(64)),
        ] {
            assert!(core_label(good).is_ok(), "{good:?}");
        }
        for bad in [
            "a\u{2028}b",
            "a\u{2029}b",
            "a\u{85}b",
            "a\tb",
            &"a".repeat(65),
        ] {
            let e = core_label(bad).unwrap_err();
            assert!(
                e.contains("one line of at most 64 characters"),
                "{bad:?}: {e}"
            );
        }
    }

    #[test]
    fn a_key_left_on_core_is_named_by_its_id() {
        let b = ClientKey {
            core: target("http://c"),
            key_id: Some("0123456789abcdef01234567".into()),
            masked: "sk******YZ".into(),
            client: "pluxy/a".into(),
        };
        let left = not_kept("full", &b, false);
        assert!(left.contains("0123456789abcdef01234567") && left.contains("sk******YZ"));
        assert!(not_kept("full", &b, true).contains("deleted on core again"));
    }

    #[test]
    fn a_removed_secret_is_refused_not_passed() {
        let d = std::env::temp_dir().join(format!("pluxy-ck-{}", crate::managed::random_key()));
        let v = Vault::open(d.join("vault"));
        let plain = v.add_secret("plain", "plain-secret-value").unwrap();
        assert_eq!(binding_of(&v, &plain, "plain").unwrap(), None);
        let b = ClientKey {
            core: target("http://c"),
            key_id: None,
            masked: "sk******YZ".into(),
            client: "pluxy/a".into(),
        };
        let bound = v
            .add_client_key("bound", "sk-ABCDEFGHIJKLMNOPQRSTUVWXYZ", b.clone())
            .unwrap();
        assert_eq!(binding_of(&v, &bound, "bound").unwrap(), Some(b));
        v.remove_secret(&bound).unwrap();
        let e = binding_of(&v, &bound, "bound").unwrap_err();
        assert_eq!(e.code, "permission");
        assert!(e.message.contains("removed"), "{}", e.message);
        let _ = std::fs::remove_dir_all(d);
    }

    const KEY: &str = "sk-ABCDEFGHIJKLMNOPQRSTUVWXYZ";

    fn fixture(name: &str) -> (std::path::PathBuf, Vault, Shared, String, String) {
        let d =
            std::env::temp_dir().join(format!("pluxy-ck-{name}-{}", crate::managed::random_key()));
        let dirs = crate::conn::Dirs {
            config: d.join("config"),
            core: d.join("core"),
            cores: d.join("cores"),
        };
        crate::conn::Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:9".into()),
            key: Some(crate::managed::random_key()),
            ..Default::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let conn = crate::conn::Connection::open(dirs, None);
        let core = conn.target().expect("connected");
        let vault = Vault::open(d.join("vault"));
        let bound = vault
            .add_client_key(
                "bound",
                KEY,
                ClientKey {
                    core,
                    key_id: None,
                    masked: masked(KEY),
                    client: "pluxy/a".into(),
                },
            )
            .unwrap();
        let plain = vault.add_secret("plain", "plain-secret-value").unwrap();
        (d, vault, Shared::new(conn), bound, plain)
    }

    fn away_and_back(conn: &Shared) {
        let mut c = conn.grab();
        let here = c.target().unwrap().origin;
        for url in ["http://127.0.0.1:10".to_string(), here] {
            c.change(crate::conn::Change {
                mode: Some(Mode::Local),
                url: Some(url),
                ..Default::default()
            })
            .unwrap();
        }
    }

    #[test]
    fn a_delivery_is_refused_when_the_connection_or_the_vault_changed_while_core_was_asked() {
        let (d, vault, conn, bound, plain) = fixture("asked");
        let deliver = |status: &dyn Fn() -> u16| {
            admitted(
                &conn,
                &vault,
                (&bound, "bound", "pluxy/a"),
                false,
                true,
                |_, key| {
                    assert_eq!(key, KEY);
                    Ok(status())
                },
            )
        };
        let revision = conn.grab().revision();
        assert_eq!(deliver(&|| 200).unwrap(), Some(revision));
        let e = deliver(&|| {
            conn.grab().sign_out().unwrap();
            200
        })
        .unwrap_err();
        assert!(
            e.code == "permission" && e.message.contains("connection changed"),
            "{}",
            e.message
        );
        let e = deliver(&|| {
            away_and_back(&conn);
            200
        })
        .unwrap_err();
        assert!(
            e.code == "permission" && e.message.contains("connection changed"),
            "{}",
            e.message
        );
        let unasked = |_: &Caller, _: &str| -> Result<u16, String> { panic!("core was asked") };
        assert_eq!(
            admitted(
                &conn,
                &vault,
                (&plain, "plain", "pluxy/b"),
                false,
                true,
                unasked
            )
            .unwrap(),
            None
        );
        assert_eq!(
            admitted(
                &conn,
                &vault,
                (&bound, "bound", "pluxy/a"),
                true,
                false,
                unasked
            )
            .unwrap(),
            None
        );
        let e = deliver(&|| {
            vault.remove_secret(&bound).unwrap();
            200
        })
        .unwrap_err();
        assert!(
            e.code == "permission" && e.message.contains("removed"),
            "{}",
            e.message
        );
        let _ = std::fs::remove_dir_all(d);
    }

    #[test]
    fn a_launch_is_refused_right_before_its_spawn_once_the_connection_or_the_vault_changed() {
        let (d, vault, conn, bound, plain) = fixture("spawn");
        let at = conn.grab().revision();
        let given = vec![(bound.clone(), Some(at)), (plain.clone(), None)];
        still_given(&conn, &vault, &given).unwrap();
        away_and_back(&conn);
        let e = still_given(&conn, &vault, &given).unwrap_err();
        assert!(e.contains("connection changed"), "{e}");
        still_given(&conn, &vault, &given[1..]).unwrap();
        let now = conn.grab().revision();
        let mixed = vec![(bound.clone(), Some(now)), (bound.clone(), Some(at))];
        assert!(still_given(&conn, &vault, &mixed).is_err());
        still_given(&conn, &vault, &[(bound.clone(), Some(now))]).unwrap();
        vault.remove_secret(&plain).unwrap();
        let e =
            still_given(&conn, &vault, &[(bound.clone(), Some(now)), (plain, None)]).unwrap_err();
        assert!(e.contains("removed"), "{e}");
        let _ = std::fs::remove_dir_all(d);
    }

    #[test]
    fn a_launch_is_refused_while_a_core_operation_runs() {
        let (d, vault, conn, bound, plain) = fixture("spawn-busy");
        let at = conn.grab().revision();
        let given = vec![(bound, Some(at)), (plain, None)];
        still_given(&conn, &vault, &given).unwrap();
        let (during, _) = conn.long(|_| still_given(&conn, &vault, &given)).unwrap();
        assert!(during.unwrap_err().contains("changing its core"));
        let _ = std::fs::remove_dir_all(d);
    }

    #[test]
    fn masks_as_core_lists_keys() {
        assert_eq!(masked("sk-ABCDEFGHIJKLMNOPQRSTUVWXYZ"), "sk******YZ");
        assert_eq!(masked("abcdefgh"), "ab******gh");
        assert_eq!(masked("short"), "**********");
        assert_eq!(masked("ébcdefgĥ"), "éb******gĥ");
    }
}
