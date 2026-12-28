use super::*;
use pluxy_program::Error;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};
use std::cell::Cell;

fn preview_of(images: &[Option<&[u8]>]) -> Value {
    json!({"targets": images.iter().map(|i| json!({"sha256": sha256_of(*i)})).collect::<Vec<_>>()})
}

#[test]
fn a_read_whose_files_changed_is_made_again_once_and_then_refused() {
    let tries = Cell::new(0);
    let out = pinned_read("the settings file", || {
        tries.set(tries.get() + 1);
        Ok((preview_of(&[Some(b"old")]), Some(b"new".to_vec())))
    });
    let e = out.err().unwrap();
    assert_eq!(tries.get(), 2);
    assert_eq!(e.code, "unavailable");
    assert_eq!(
        e.message,
        "the settings file changed while it was read: read it again"
    );
    let tries = Cell::new(0);
    let (_, bytes) = pinned_read("the config", || {
        tries.set(tries.get() + 1);
        let now: &[u8] = if tries.get() == 1 { b"old" } else { b"new" };
        Ok((preview_of(&[Some(b"new")]), Some(now.to_vec())))
    })
    .unwrap();
    assert_eq!((tries.get(), bytes), (2, Some(b"new".to_vec())));
}

#[test]
fn a_retry_returns_the_updated_pin_with_the_matching_bytes() {
    let mut tries = 0;
    let (preview, bytes) = pinned_read("the config file", || {
        tries += 1;
        let pin: &[u8] = if tries == 1 { b"old" } else { b"new" };
        Ok((preview_of(&[Some(pin)]), Some(b"new".to_vec())))
    })
    .unwrap();
    assert_eq!((tries, bytes), (2, Some(b"new".to_vec())));
    assert_eq!(preview, preview_of(&[Some(b"new")]));
}

#[test]
fn a_single_absent_file_matches_a_null_pin() {
    let preview = json!({"targets": [{"sha256": null}]});
    let (pinned, bytes) = pinned_read("the config file", || Ok((preview.clone(), None))).unwrap();
    assert_eq!((pinned, bytes), (preview, None));
}

#[test]
fn every_file_of_a_set_must_match_its_pin() {
    let same: [Option<Vec<u8>>; 2] = [Some(b"a".to_vec()), None];
    let ok = pinned_read("a file", || {
        Ok((preview_of(&[Some(b"a"), None]), same.clone()))
    });
    assert!(ok.is_ok());
    let second_changed: [Option<Vec<u8>>; 2] = [Some(b"a".to_vec()), Some(b"b".to_vec())];
    let refused = pinned_read("a file", || {
        Ok((preview_of(&[Some(b"a"), None]), second_changed.clone()))
    });
    assert!(refused.is_err());
}

#[test]
fn a_read_that_fails_is_not_made_again() {
    let tries = Cell::new(0);
    let out: Result<(Value, Option<Vec<u8>>), Error> = pinned_read("a file", || {
        tries.set(tries.get() + 1);
        Err(Error::not_found("gone"))
    });
    assert_eq!(
        (tries.get(), out.err().unwrap().code.as_str()),
        (1, "not_found")
    );
}

fn index(v: &Value) -> Result<usize, Error> {
    v.as_u64()
        .map(|n| n as usize)
        .ok_or_else(|| Error::invalid_request("not an index"))
}

#[test]
fn a_target_list_has_exactly_the_files_expected_and_each_is_read_in_order() {
    let two = |v: Value| targets::<usize, 2>(&v, "two files", index);
    assert_eq!(two(json!({"targets": [3, 4]})).unwrap(), [3, 4]);
    for bad in [
        json!({}),
        json!({"targets": "x"}),
        json!({"targets": []}),
        json!({"targets": [1]}),
        json!({"targets": [1, 2, 3]}),
    ] {
        let e = two(bad).err().unwrap();
        assert_eq!(
            (e.code.as_str(), e.message.as_str()),
            ("invalid_request", "two files")
        );
    }
    let e = two(json!({"targets": [1, "x"]})).err().unwrap();
    assert_eq!(e.message, "not an index");
    assert_eq!(
        one_target(&json!({"targets": [7]}), "one file", index).unwrap(),
        7
    );
    assert!(one_target(&json!({"targets": [7, 8]}), "one file", index).is_err());
}

#[test]
fn command_arguments_can_repeat_but_tool_approvals_must_be_distinct() {
    let command = if cfg!(windows) {
        "C:/pluxy.exe"
    } else {
        "/opt/pluxy"
    };
    let args = ["mcp", "--flag", "one", "--flag", "two"];
    let mut input = json!({
        "server": "pluxy", "command": command, "args": args, "allow": ["status", "quota"],
    });
    assert_eq!(AgentTools::from_input(&input).unwrap().args, args);
    input["allow"] = json!(["status", "status"]);
    assert!(AgentTools::from_input(&input).is_err());
}

#[test]
fn the_base_url_is_an_http_or_https_address_whatever_the_case_of_its_scheme() {
    for ok in [
        "http://127.0.0.1:8317",
        "https://core.example",
        "HTTP://127.0.0.1:8317",
        "Https://core.example/v1",
        "https://[::1]:8317/",
    ] {
        assert!(check_base_url(ok).is_ok(), "{ok}");
    }
    let long = format!("http://{}", "a".repeat(2048));
    for bad in [
        "",
        "ftp://core",
        "127.0.0.1:8317",
        "http:/core",
        "http://",
        "HTTPS://",
        "http:///v1",
        "https://?query",
        "http://#fragment",
        "http://:8317",
        "https://user@/v1",
        "htt",
        "http://a b",
        "http://a\nb",
        "xhttp://core",
        long.as_str(),
    ] {
        let e = check_base_url(bad).expect_err(bad);
        assert_eq!(
            e.message, "base_url is the core's http:// or https:// address",
            "{bad}"
        );
    }
    assert!(check_base_url_with("http://core/${x}", |b| !b.contains("${")).is_err());
    assert!(check_base_url_with("http://core/x", |b| !b.contains("${")).is_ok());
    assert!(check_base_url("é").is_err());
}

#[test]
fn a_key_is_one_word_of_at_most_4096_bytes() {
    assert!(check_key("sk-test").is_ok());
    assert!(check_key(&"k".repeat(4096)).is_ok());
    for bad in ["", "a key", "a\tb", "a\nb", "a\u{7f}b"] {
        assert_eq!(
            check_key(bad).err().unwrap().message,
            "the key is empty or not a usable key",
            "{bad:?}"
        );
    }
    assert!(check_key(&"k".repeat(4097)).is_err());
    assert!(check_key_with("!cmd", |k| !k.starts_with('!')).is_err());
    assert!(check_key_with("cmd", |k| !k.starts_with('!')).is_ok());
}

#[test]
fn a_missing_folder_is_made_private_with_the_folders_above_it_and_left_alone_once_there() {
    let base = std::env::temp_dir().join(format!("setup-folder-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&base);
    let folder = base.join(".config").join("tool");
    assert!(make_folder(&folder).unwrap());
    assert!(pluxy_files::is_private(&folder).unwrap());
    #[cfg(unix)]
    assert!(pluxy_files::is_private(folder.parent().unwrap()).unwrap());
    assert!(!make_folder(&folder).unwrap());
    std::fs::remove_dir(&folder).unwrap();
    std::fs::write(&folder, "").unwrap();
    assert!(make_folder(&folder).is_err());
    std::fs::remove_dir_all(base).unwrap();
}

#[test]
fn a_folder_made_for_a_call_goes_with_it_and_one_that_was_there_stays() {
    let base = std::env::temp_dir().join(format!("setup-with-folder-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&base);
    std::fs::create_dir_all(&base).unwrap();
    let folder = base.join("tool");
    assert!(with_folder(&folder, || Ok(folder.is_dir())).unwrap());
    assert!(!folder.exists());
    with_folder(&folder, || Err::<(), _>(Error::internal("failed"))).unwrap_err();
    assert!(!folder.exists());
    std::fs::create_dir(&folder).unwrap();
    with_folder(&folder, || Ok(())).unwrap();
    assert!(folder.exists());
    std::fs::remove_dir_all(base).unwrap();
}

#[test]
fn a_missing_folder_is_not_found_and_a_present_one_is_not() {
    let base = std::env::temp_dir().join(format!("setup-require-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&base);
    let e = require_folder(&base, "The tool's folder").unwrap_err();
    assert_eq!(e.code, "not_found");
    assert!(e.message.contains("folders operation"), "{e}");
    std::fs::create_dir_all(&base).unwrap();
    require_folder(&base, "The tool's folder").unwrap();
    std::fs::remove_dir_all(base).unwrap();
}

#[test]
fn an_explicit_folder_is_absolute_and_only_some_tools_expand_the_home_folder() {
    let home = std::env::temp_dir().join("pluxy-setup-explicit-home");
    let at = |folder: &str| Base {
        home: Some(home.clone().into_os_string()),
        folder: Some(folder.into()),
    };
    let abs = std::env::temp_dir().join("elsewhere");
    let abs_text = abs.to_str().unwrap();
    assert_eq!(
        at(abs_text).explicit("T", false).unwrap(),
        Some(abs.clone())
    );
    assert_eq!(at("").explicit("T", true).unwrap(), None);
    assert_eq!(Base::default().explicit("T", true).unwrap(), None);
    assert_eq!(
        at("~/agent").explicit("T", true).unwrap(),
        Some(home.join("agent"))
    );
    assert_eq!(at("~").explicit("T", true).unwrap(), Some(home.clone()));
    for tilde in [false, true] {
        let e = at("relative/agent").explicit("T", tilde).unwrap_err();
        assert!(e.message.contains("T must be an absolute path"), "{e}");
    }
    assert!(at("~/agent").explicit("T", false).is_err());
}

fn with_sdk(entry: serde_json::Value, id: &str, efforts: &[&str]) -> serde_json::Value {
    let mut e = entry.as_object().unwrap().clone();
    let efforts: Vec<String> = efforts.iter().map(|e| e.to_string()).collect();
    crate::set_model_sdk(&mut e, id, &efforts);
    e.into()
}

#[test]
fn claude_and_gpt_models_use_their_own_api_and_the_rest_chat_completions() {
    for (id, npm) in [
        ("claude-opus-5-5", json!("@ai-sdk/anthropic")),
        ("work/claude-haiku-5-5", json!("@ai-sdk/anthropic")),
        ("GPT-6.1-sol", json!("@ai-sdk/openai")),
        ("gpt-oss-120b", json!(null)),
        ("gemini-3-pro", json!(null)),
        ("deepseek-v4", json!(null)),
    ] {
        assert_eq!(with_sdk(json!({}), id, &[])["provider"]["npm"], npm, "{id}");
    }
}

#[test]
fn a_claude_entry_drops_the_chat_efforts_an_older_pluxy_wrote_and_keeps_the_persons() {
    let old = json!({"variants": {
        "low": {"reasoningEffort": "low"},
        "high": {"reasoningEffort": "high"},
        "mine": {"thinking": {"type": "disabled"}}
    }});
    assert_eq!(
        with_sdk(old, "claude-opus-5-5", &["low", "high"]),
        json!({
            "variants": {"mine": {"thinking": {"type": "disabled"}}},
            "provider": {"npm": "@ai-sdk/anthropic"}
        })
    );
}

#[test]
fn a_package_the_person_chose_for_a_model_stays() {
    let theirs = json!({"provider": {"npm": "@ai-sdk/openai-compatible"}});
    assert_eq!(
        with_sdk(theirs, "claude-opus-5-5", &["high"]),
        json!({
            "provider": {"npm": "@ai-sdk/openai-compatible"},
            "variants": {"high": {"reasoningEffort": "high"}}
        })
    );
}
