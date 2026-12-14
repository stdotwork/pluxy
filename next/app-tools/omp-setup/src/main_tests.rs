use crate::{config_of, Selection};
use pluxy_program::Error;
use pluxy_setup::pinned_read;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};
use std::cell::Cell;

fn tmp() -> std::path::PathBuf {
    let d = std::env::temp_dir().join(format!(
        "omp-setup-main-test-{}-{:?}",
        std::process::id(),
        std::thread::current().id()
    ));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

fn read_of(pinned: [&[u8]; 2], read: [&[u8]; 2]) -> (Value, [Option<Vec<u8>>; 2]) {
    (
        json!({"targets": [{"sha256": sha256_of(Some(pinned[0]))}, {"sha256": sha256_of(Some(pinned[1]))}]}),
        [Some(read[0].to_vec()), Some(read[1].to_vec())],
    )
}

#[test]
fn the_values_read_back_are_the_pinned_files_or_the_read_is_refused() {
    let n = Cell::new(0);
    let (_, bytes) = pinned_read(crate::CHANGED, || {
        n.set(n.get() + 1);
        Ok::<_, Error>(if n.get() == 1 {
            read_of([b"a: 1\n", b"b: 1\n"], [b"a: 1\n", b"b: 2\n"])
        } else {
            read_of([b"a: 1\n", b"b: 2\n"], [b"a: 1\n", b"b: 2\n"])
        })
    })
    .unwrap();
    assert_eq!(
        (n.get(), bytes[1].clone().unwrap()),
        (2, b"b: 2\n".to_vec())
    );
    let e = pinned_read(crate::CHANGED, || {
        Ok(read_of([b"a: 1\n", b"b: 1\n"], [b"a: 2\n", b"b: 1\n"]))
    })
    .unwrap_err();
    assert!(e.message.contains("changed while it was read"), "{e}");
    let none = json!({"targets": [{"sha256": null}, {"sha256": null}]});
    let (_, b) = pinned_read(crate::CHANGED, || Ok((none.clone(), [None, None]))).unwrap();
    assert_eq!(b, [None, None]);
}

#[test]
fn files_oh_my_pi_would_not_take_are_reported_refused_not_failed() {
    let dir = tmp();
    let sels = [
        Selection::File(dir.join("models.yml")),
        Selection::File(dir.join("config.yml")),
    ];
    let v = config_of(&sels, Some(b"providers: [a]\n"), None, None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("providers"), "{v}");
    let v = config_of(&sels, None, Some(b"a:\n\tb: 1\n"), None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("YAML"), "{v}");
    std::fs::write(dir.join("models.json"), "{}").unwrap();
    let v = config_of(&sels, None, None, None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("models.json"), "{v}");
    std::fs::remove_file(dir.join("models.json")).unwrap();
    assert_eq!(
        config_of(&sels, None, None, None)["state"],
        "not-configured"
    );
    std::fs::remove_dir_all(dir).unwrap();
}

fn program_file(p: &std::path::Path) {
    std::fs::create_dir_all(p.parent().unwrap()).unwrap();
    std::fs::write(p, "MZ").unwrap();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        std::fs::set_permissions(p, std::fs::Permissions::from_mode(0o755)).unwrap();
    }
}

#[test]
fn the_recipe_starts_the_first_installed_omp_this_system_runs_else_the_one_on_path() {
    let d = tmp();
    let (home, local) = (d.join("home"), d.join("local"));
    let program = |os: &str, local: Option<&std::path::Path>| {
        crate::recipe(os, &home, local)["program"].clone()
    };
    for os in ["linux", "macos", "windows"] {
        assert_eq!(program(os, Some(&local)), "omp", "{os}");
    }
    let (script, script_exe) = (
        home.join(".local/bin/omp"),
        local.join("omp").join("omp.exe"),
    );
    program_file(&script);
    program_file(&script_exe);
    let unix = |p: &std::path::Path| if cfg!(unix) { json!(p) } else { json!("omp") };
    assert_eq!(program("linux", None), unix(&script));
    assert_eq!(program("macos", None), unix(&script));
    assert_eq!(program("windows", Some(&local)), json!(script_exe));
    assert_eq!(program("windows", None), "omp");
    assert_eq!(
        program("windows", Some(std::path::Path::new("local"))),
        "omp"
    );
    let (bun, bun_exe) = (
        home.join(".bun/bin/omp"),
        home.join(".bun").join("bin").join("omp.exe"),
    );
    program_file(&bun);
    program_file(&bun_exe);
    assert_eq!(program("linux", None), unix(&bun));
    assert_eq!(program("macos", None), unix(&bun));
    assert_eq!(program("windows", Some(&local)), json!(bun_exe));
    std::fs::remove_dir_all(d).unwrap();
}

fn vars(pairs: &[(&str, &str)]) -> impl Fn(&str) -> Option<std::ffi::OsString> {
    let pairs: Vec<(String, std::ffi::OsString)> = pairs
        .iter()
        .map(|(k, v)| (k.to_string(), std::ffi::OsString::from(v)))
        .collect();
    move |k| pairs.iter().find(|(n, _)| n == k).map(|(_, v)| v.clone())
}

#[test]
fn the_agent_folder_follows_oh_my_pi_s_own_variables() {
    let home = tmp();
    let h = home.to_str().unwrap();
    let moved = tmp().join("agent-moved");
    let m = moved.to_str().unwrap();
    let agent = |pairs: &[(&str, &str)]| crate::agent_dir(&vars(pairs));
    assert_eq!(
        agent(&[("HOME", h)]).unwrap(),
        home.join(".omp").join("agent")
    );
    assert_eq!(
        agent(&[("HOME", h), ("PI_CONFIG_DIR", ".omp-work")]).unwrap(),
        home.join(".omp-work").join("agent")
    );
    assert_eq!(
        agent(&[("HOME", h), ("PI_CODING_AGENT_DIR", m)]).unwrap(),
        moved
    );
    assert_eq!(
        agent(&[("HOME", h), ("OMP_PROFILE", "work")]).unwrap(),
        home.join(".omp")
            .join("profiles")
            .join("work")
            .join("agent")
    );
    assert_eq!(
        agent(&[("HOME", h), ("PI_PROFILE", "legacy")]).unwrap(),
        home.join(".omp")
            .join("profiles")
            .join("legacy")
            .join("agent")
    );
    assert_eq!(
        agent(&[("HOME", h), ("OMP_PROFILE", ""), ("PI_PROFILE", "legacy")]).unwrap(),
        home.join(".omp").join("agent")
    );
    assert_eq!(
        agent(&[
            ("HOME", h),
            ("OMP_PROFILE", "work"),
            ("PI_CODING_AGENT_DIR", m)
        ])
        .unwrap(),
        home.join(".omp")
            .join("profiles")
            .join("work")
            .join("agent")
    );
    assert!(agent(&[("HOME", h), ("OMP_PROFILE", "../x")]).is_err());
    assert!(agent(&[("HOME", h), ("OMP_PROFILE", "nul")]).is_err());
    for dir in [
        "..", ".", "/etc", "C:", "D:foo", "...", ".omp.", "NUL", "con.omp", "a<b",
    ] {
        let e = agent(&[("HOME", h), ("PI_CONFIG_DIR", dir)]).unwrap_err();
        assert!(e.message.contains("PI_CONFIG_DIR"), "{dir:?}: {e}");
    }
    assert_eq!(
        agent(&[
            ("HOME", h),
            ("PI_CONFIG_DIR", ".."),
            ("PI_CODING_AGENT_DIR", m)
        ])
        .unwrap(),
        moved
    );
    let e = agent(&[("HOME", h), ("PI_CODING_AGENT_DIR", "agent")]).unwrap_err();
    assert!(
        e.message
            .contains("PI_CODING_AGENT_DIR must be an absolute path"),
        "{e}"
    );
}
