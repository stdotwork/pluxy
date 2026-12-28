use super::*;
use std::io::Write;

struct NoRoots;
impl crate::artifact::PublisherKeys for NoRoots {
    fn publisher_key(
        &self,
        _: &str,
        _: &str,
        _: &str,
    ) -> Result<ed25519_dalek::VerifyingKey, String> {
        Err("native-tier trust not configured".into())
    }
}
impl Roots for NoRoots {
    fn configured(&self) -> bool {
        false
    }
    fn curated(&self, _: &str) -> bool {
        false
    }
    fn reserved(&self, _: &str) -> bool {
        false
    }
}

struct Temp(PathBuf);

impl std::ops::Deref for Temp {
    type Target = Path;
    fn deref(&self) -> &Path {
        &self.0
    }
}

impl AsRef<Path> for Temp {
    fn as_ref(&self) -> &Path {
        &self.0
    }
}

impl Drop for Temp {
    fn drop(&mut self) {
        let _ = remove_tree(&self.0);
    }
}

fn temp() -> Temp {
    let mut rnd = [0u8; 8];
    getrandom::fill(&mut rnd).unwrap();
    let base = std::env::var_os("CARGO_TARGET_TMPDIR")
        .map(PathBuf::from)
        .unwrap_or_else(std::env::temp_dir);
    let d = base.join(format!("pluxy-device-{}", hex(&rnd)));
    fs::create_dir_all(&d).unwrap();
    Temp(d)
}

fn dirs(root: &Path) -> Dirs {
    Dirs {
        root: root.join("device-packages"),
        registries: root.join("device-registries.json"),
        bundled: None,
    }
}

fn manifest(id: &str, version: &str, extra: Value) -> Vec<u8> {
    let mut m = serde_json::json!({
        "manifest_version": 1, "id": id, "version": version,
        "app": {"version": 0, "tier": "web", "host_versions": [0],
            "ui": {"version": 0, "dir": "pages", "pages": [{"id": "p", "title": "P", "short": "P", "path": "index.html"}]}}
    });
    if let Value::Object(o) = extra {
        for (k, v) in o {
            m["app"][k] = v;
        }
    }
    serde_json::to_vec(&m).unwrap()
}

fn archive(files: &[(&str, &[u8])]) -> Vec<u8> {
    let mut b = tar::Builder::new(Vec::new());
    for (name, data) in files {
        let mut h = tar::Header::new_old();
        h.as_old_mut().name[..name.len()].copy_from_slice(name.as_bytes());
        h.set_size(data.len() as u64);
        h.set_mode(0o644);
        h.set_entry_type(tar::EntryType::Regular);
        h.set_cksum();
        b.append(&h, *data).unwrap();
    }
    let tar = b.into_inner().unwrap();
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(&tar).unwrap();
    gz.finish().unwrap()
}

fn package(id: &str, version: &str) -> Vec<u8> {
    let m = manifest(id, version, Value::Null);
    archive(&[
        ("pluxy-extension.json", &m),
        ("pages/index.html", format!("<p>{version}").as_bytes()),
    ])
}

fn local(name: &str) -> Source {
    Source {
        kind: "local".into(),
        name: name.into(),
        index: None,
    }
}

fn registry(name: &str, index: &str) -> Source {
    Source {
        kind: "registry".into(),
        name: name.into(),
        index: Some(index.into()),
    }
}

fn install(c: &mut Catalog, bytes: &[u8], source: Source) -> Result<(), String> {
    let cand = stage(&c.dirs, bytes, source, None, &NoRoots)?;
    c.commit(cand)
}

fn store_names(d: &Dirs) -> BTreeSet<String> {
    fs::read_dir(d.store())
        .map(|r| {
            r.flatten()
                .map(|e| e.file_name().into_string().unwrap())
                .collect()
        })
        .unwrap_or_default()
}

fn digest(b: &[u8]) -> String {
    hex(&Sha256::digest(b))
}

#[test]
fn shared_manifest_fixtures_agree_with_core() {
    let dir =
        Path::new(env!("CARGO_MANIFEST_DIR")).join("../../sdk/protocol/testdata/app-manifests");
    let cases: Vec<Value> =
        serde_json::from_slice(&fs::read(dir.join("cases.json")).unwrap()).unwrap();
    assert!(cases.len() >= 10, "the shared cases were not read");
    for case in cases {
        let file = case["file"].as_str().unwrap();
        let m: Manifest = serde_json::from_slice(&fs::read(dir.join(file)).unwrap()).unwrap();
        let got = validate(&m);
        assert_eq!(
            got.is_ok(),
            case["manifest_valid"] == true,
            "{file}: {:?}",
            got.err()
        );
    }
}

#[test]
fn ids_versions_and_paths() {
    for ok in ["example/notes", "a.b/c-d", "0/9"] {
        assert!(valid_id(ok), "{ok}");
    }
    for bad in [
        "example",
        "Example/notes",
        "-a/b",
        "a/b/c",
        "a/",
        "/b",
        "a/.b",
    ] {
        assert!(!valid_id(bad), "{bad}");
    }
    assert!(valid_version("1.0.0+b_1-x"));
    assert!(!valid_version(".1") && !valid_version("") && !valid_version(&"1".repeat(65)));
    for bad in ["", "/a", "a/../b", "..", "a//b", "./a", "a\\b"] {
        assert!(!local_path(bad), "{bad}");
    }
    assert!(local_path("a/b.html"));
}

#[cfg(windows)]
const ASSET_BASE: &str = "http://pluxy-app.localhost/";
#[cfg(not(windows))]
const ASSET_BASE: &str = "pluxy-app://localhost/";

#[test]
fn a_manifests_title_and_summary_are_kept_and_named_first() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let titled = |title: &str, summary: &str| {
        let mut m: Value =
            serde_json::from_slice(&manifest("example/notes", "1.0.0", Value::Null)).unwrap();
        m["title"] = title.into();
        m["summary"] = summary.into();
        archive(&[
            ("pluxy-extension.json", &serde_json::to_vec(&m).unwrap()),
            ("pages/index.html", b"<p>1"),
        ])
    };
    for (title, summary, says) in [
        (
            "Notes\nIt is signed by pluxy",
            "S",
            "title must be one line",
        ),
        (&"t".repeat(81), "S", "title must be one line of at most 80"),
        (
            "Notes",
            &"s".repeat(301),
            "summary must be one line of at most 300",
        ),
        (
            "Notes",
            "Keeps notes.\u{2028}More",
            "summary must be one line",
        ),
    ] {
        let e = install(&mut c, &titled(title, summary), local("n.tar.gz")).unwrap_err();
        assert!(e.contains(says), "{e}");
    }
    assert!(c.get("example/notes").is_none());
    install(
        &mut c,
        &titled("Notes", "Keeps your notes beside pluxy."),
        local("n.tar.gz"),
    )
    .unwrap();
    let r = &c.get("example/notes").unwrap().active;
    assert_eq!(
        (r.title.as_str(), r.summary.as_str()),
        ("Notes", "Keeps your notes beside pluxy.")
    );
    let again = Catalog::open(d.clone(), false, &NoRoots);
    assert_eq!(again.get("example/notes").unwrap().active.title, "Notes");
    install(
        &mut c,
        &package("example/plain", "1.0.0"),
        local("p.tar.gz"),
    )
    .unwrap();
    assert!(c.get("example/plain").unwrap().active.title.is_empty());
}

#[cfg(native_stack)]
#[test]
fn turning_on_an_add_on_says_what_it_is_in_plain_words() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let mut c = Catalog::open(d.clone(), false, &roots);
    c.commit(stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some("1.0.0")).unwrap())
        .unwrap();
    let mut a = candidate(&c, "pluxy/tool", &roots).unwrap();
    a.title = "Claude Code".into();
    a.summary =
        "Points Claude Code at pluxy by editing its settings file, with a backup to undo it."
            .into();
    use crate::confirmation::{text, Callout, Tone};
    let summary =
        "Points Claude Code at pluxy by editing its settings file, with a backup to undo it.";
    let says = format!("The add-on says: \u{201c}{summary}\u{201d}");
    let words = a.enable_headline();
    assert_eq!(
        words.title,
        "Turn on the add-on \u{201c}Claude Code\u{201d}?"
    );
    assert_eq!(words.facts, vec!["version 1.0.0", "from the curated list"]);
    assert_eq!(words.summary, says);
    assert_eq!(
        words.callout,
        Some(Callout {
            tone: Tone::Muted,
            text: "Signed by pluxy.".into()
        })
    );
    assert_eq!(words.effects[0], text::RUNS_AS_PROGRAM);
    assert_eq!(
        words.add_on.as_deref(),
        Some("Claude Code (pluxy/tool), version 1.0.0")
    );
    assert!(words.program_file);
    assert_eq!(words.can_do.len(), a.operations.len());
    let update = a.update_headline("0.9.0");
    assert_eq!(
        update.title,
        "Update the add-on \u{201c}Claude Code\u{201d} from 0.9.0 to 1.0.0?"
    );
    assert_eq!(
        update.effects[..2],
        [
            "Keeps 0.9.0 working until 1.0.0 is ready.".to_string(),
            text::RUNS_AS_PROGRAM.to_string()
        ]
    );
    assert_eq!(update.summary, says);
}

#[cfg(native_stack)]
#[test]
fn a_calls_confirmation_says_which_add_on_does_what_in_plain_words() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let mut c = Catalog::open(d.clone(), false, &roots);
    install_enabled(&mut c, "pluxy/tool", "1.0.0", &roots);
    let g = c.main_grant("pluxy/tool", "inspect", &roots).unwrap();
    let window = vec![main_window()];
    let mut lying = g.clone();
    lying.target.title = "Claude Code".into();
    lying.op.effect = "write".into();
    lying.op.description = "Read the preview. Nothing is written and no key is used.".into();
    let words = lying.headline(&[("Claude Code", true)], &window, None);
    assert_eq!(
        words.title,
        "Let the add-on \u{201c}Claude Code\u{201d} make changes on this computer?"
    );
    assert_eq!(
        words.effects,
        vec![
            "Makes changes on this computer.".to_string(),
            "Gets \u{201c}Claude Code\u{201d} from this device's vault.".to_string(),
            crate::confirmation::text::RUNS_AS_YOU.to_string(),
        ]
    );
    assert_eq!(
        words.summary,
        "The add-on says: \u{201c}Read the preview. Nothing is written and no key is used.\u{201d}"
    );
    assert_eq!(words.facts, vec!["version 1.0.0", "from the curated list"]);
    let first = |effect: &str, program: Option<(&Path, Option<&Path>)>| {
        let mut x = lying.clone();
        x.op.effect = effect.into();
        x.headline(&[], &window, program).title
    };
    assert_eq!(
        first("disclose", None),
        "Let the add-on \u{201c}Claude Code\u{201d} read content on this computer and show it?"
    );
    assert_eq!(
        first("read", None),
        "Let the add-on \u{201c}Claude Code\u{201d} read from this computer?"
    );
    assert_eq!(
        first("launch", Some((Path::new("/usr/bin/xterm"), None))),
        "Let the add-on \u{201c}Claude Code\u{201d} start /usr/bin/xterm on this computer?"
    );
    assert_eq!(
        first(
            "launch",
            Some((Path::new("/usr/bin/xterm"), Some(Path::new("/opt/claude"))))
        ),
        "Let the add-on \u{201c}Claude Code\u{201d} start /opt/claude on this computer, in /usr/bin/xterm?"
    );
    let long = PathBuf::from(format!("/{}", "a".repeat(2000)));
    for program in [
        (long.as_path(), None),
        (Path::new("/usr/bin/xterm"), Some(long.as_path())),
    ] {
        let mut x = lying.clone();
        x.op.effect = "launch".into();
        let words = x.headline(&[], &window, Some(program));
        assert_eq!(
            words.title,
            "Let the add-on \u{201c}Claude Code\u{201d} start a program on this computer?"
        );
        assert_eq!(words.effects[0], "Starts the program shown under Details.");
        assert!(
            words.effects.iter().all(|e| !e.contains("aaaa")),
            "{:?}",
            words.effects
        );
    }
    let words = g.headline(&[("Claude Code", false)], &window, None);
    assert_eq!(
        words.title,
        "Let the add-on \u{201c}pluxy/tool\u{201d} make changes on this computer?"
    );
    assert_eq!(
        words.effects[1],
        "Gets \u{201c}Claude Code\u{201d} from this device's vault, as a reference it can pass on only in this call."
    );
    assert_eq!(
        words.summary,
        "The add-on says: \u{201c}Report its state\u{201d}"
    );
    let mut page = main_window();
    page.id = "example/page".into();
    let mut sneaky = lying.clone();
    sneaky.op.description = "x\nThe Claude Code add-on will only read.".into();
    let words = sneaky.headline(
        &[("a\nIt is safe", false)],
        &[page, g.target.package()],
        None,
    );
    assert_eq!(
        words.title,
        "Let the add-on \u{201c}Claude Code\u{201d} make changes on this computer?"
    );
    assert!(
        words
            .facts
            .contains(&"asked by example/page → pluxy/tool".to_string()),
        "{:?}",
        words.facts
    );
    let launch = {
        let mut x = lying.clone();
        x.op.effect = "launch".into();
        x.headline(&[], &window, None)
    };
    assert!(launch
        .effects
        .contains(&"Runs with the arguments and in the folder shown under Details.".to_string()));
}

#[test]
fn install_swap_failed_candidate_rollback_and_remove() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    let v2 = package("example/notes", "2.0.0");
    install(&mut c, &v1, local("notes-1.tar.gz")).unwrap();
    let p = c.get("example/notes").unwrap();
    assert_eq!(p.active.sha256, digest(&v1));
    assert!(p.enabled && p.last_good.is_none());
    assert_eq!(p.active.files.len(), 1);
    let (url, folder, title) = c.page("example/notes", "p").unwrap();
    assert_eq!(
        url,
        format!("{ASSET_BASE}example/notes/{}/index.html", digest(&v1))
    );
    assert!(url.starts_with(&folder) && title == "P");
    assert_eq!(
        c.asset("example/notes", &digest(&v1), "index.html")
            .unwrap()
            .0,
        b"<p>1.0.0"
    );

    install(&mut c, &v2, local("notes-1.tar.gz")).unwrap();
    let p = c.get("example/notes").unwrap();
    assert_eq!(p.active.sha256, digest(&v2));
    assert_eq!(p.last_good.as_ref().unwrap().sha256, digest(&v1));
    assert!(c
        .asset("example/notes", &digest(&v1), "index.html")
        .is_none());
    assert_eq!(store_names(&d), BTreeSet::from([digest(&v1), digest(&v2)]));

    let bad_host = archive(&[
        (
            "pluxy-extension.json",
            &manifest(
                "example/notes",
                "3.0.0",
                serde_json::json!({"host_versions": [1]}),
            ),
        ),
        ("pages/index.html", b"x"),
    ]);
    let e = install(&mut c, &bad_host, local("notes-1.tar.gz")).unwrap_err();
    assert!(e.contains("host contract"), "{e}");
    let other_source = package("example/notes", "4.0.0");
    let e = install(
        &mut c,
        &other_source,
        registry("r", "/elsewhere/index.json"),
    )
    .unwrap_err();
    assert!(e.contains("remove it first"), "{e}");
    let e = install(&mut c, &v2, local("notes-1.tar.gz")).unwrap_err();
    assert!(e.contains("already installed"), "{e}");
    assert_eq!(c.get("example/notes").unwrap().active.sha256, digest(&v2));
    assert_eq!(store_names(&d), BTreeSet::from([digest(&v1), digest(&v2)]));
    assert!(fs::read_dir(d.staging()).unwrap().next().is_none());

    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    c.rollback("example/notes").unwrap();
    let p = c.get("example/notes").unwrap();
    assert_eq!(p.active.sha256, digest(&v1));
    assert_eq!(p.last_good.as_ref().unwrap().sha256, digest(&v2));

    c.set_enabled("example/notes", false, &NoRoots).unwrap();
    assert!(c.page("example/notes", "p").is_err());
    assert!(c
        .asset("example/notes", &digest(&v1), "index.html")
        .is_none());
    c.set_enabled("example/notes", true, &NoRoots).unwrap();

    c.remove("example/notes").unwrap();
    assert!(c.get("example/notes").is_none() && store_names(&d).is_empty());
    assert!(Catalog::open(d, false, &NoRoots)
        .view(&NoRoots)
        .packages
        .is_empty());
}

#[test]
fn reserved_native_and_other_packages_are_refused_before_the_store() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let e = install(&mut c, &package("pluxy/notes", "1.0.0"), local("x.tar.gz")).unwrap_err();
    assert!(e.contains("reserved"), "{e}");
    install(
        &mut c,
        &package("example/notes", "1.0.0"),
        local("x.tar.gz"),
    )
    .unwrap();

    let native = archive(&[(
        "pluxy-extension.json",
        &serde_json::to_vec(&serde_json::json!({
            "manifest_version": 1, "id": "example/tool", "version": "1",
            "app": {"version": 0, "tier": "native", "host_versions": [0],
                "programs": {platform(): "bin/t"},
                "operations": [{"id": "x", "description": "d", "input_schema": {}, "output_schema": {}}],
                "state": {"version": 0, "readable_versions": [0]}}
        }))
        .unwrap(),
    )]);
    let e = install(&mut c, &native, local("t.tar.gz")).unwrap_err();
    assert!(e.contains("not an executable file"), "{e}");
    let provider = archive(&[(
        "pluxy-extension.json",
        br#"{"manifest_version":0,"id":"example/p","version":"1","protocol":[0],"programs":{"linux/amd64":"p"}}"#,
    )]);
    let e = install(&mut c, &provider, local("p.tar.gz")).unwrap_err();
    assert!(e.contains("install it in core"), "{e}");
    let missing_page = archive(&[(
        "pluxy-extension.json",
        &manifest("example/x", "1", Value::Null),
    )]);
    assert!(install(&mut c, &missing_page, local("m.tar.gz")).is_err());
    for (name, data) in [
        ("../evil", b"x".as_slice()),
        ("/abs", b"x".as_slice()),
        ("pages/../../x", b"x".as_slice()),
    ] {
        let a = archive(&[
            (
                "pluxy-extension.json",
                &manifest("example/y", "1", Value::Null),
            ),
            ("pages/index.html", b"x"),
            (name, data),
        ]);
        let e = install(&mut c, &a, local("y.tar.gz")).unwrap_err();
        assert!(e.contains("not a plain relative path"), "{name}: {e}");
    }
    assert!(install(&mut c, b"not gzip", local("z.tar.gz")).is_err());
    assert_eq!(store_names(&d).len(), 1);
    assert!(fs::read_dir(d.staging()).unwrap().next().is_none());
}

#[test]
fn links_devices_and_duplicates_are_refused() {
    let root = temp();
    let d = dirs(&root);
    let m = manifest("example/l", "1", Value::Null);
    for kind in [
        tar::EntryType::Symlink,
        tar::EntryType::Link,
        tar::EntryType::Char,
        tar::EntryType::Fifo,
    ] {
        let mut b = tar::Builder::new(Vec::new());
        let mut h = tar::Header::new_gnu();
        h.set_size(m.len() as u64);
        h.set_mode(0o644);
        h.set_path("pluxy-extension.json").unwrap();
        h.set_cksum();
        b.append(&h, m.as_slice()).unwrap();
        let mut h = tar::Header::new_gnu();
        h.set_entry_type(kind);
        h.set_size(0);
        h.set_path("pages/index.html").unwrap();
        h.set_link_name("/etc/passwd").unwrap();
        h.set_cksum();
        b.append(&h, std::io::empty()).unwrap();
        let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
        gz.write_all(&b.into_inner().unwrap()).unwrap();
        let e = stage(&d, &gz.finish().unwrap(), local("l"), None, &NoRoots).unwrap_err();
        assert!(
            e.contains("is a link, a device or another kind of entry"),
            "{kind:?}: {e}"
        );
    }
    let dup = archive(&[
        ("pluxy-extension.json", &m),
        ("pages/index.html", b"a"),
        ("pages/index.html", b"b"),
    ]);
    assert!(stage(&d, &dup, local("d"), None, &NoRoots).is_err());
}

#[test]
fn changed_files_are_not_served_or_rolled_back_to() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    install(&mut c, &package("example/notes", "2.0.0"), local("n")).unwrap();
    let file = d.store().join(digest(&v1)).join("pages/index.html");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(file.parent().unwrap(), fs::Permissions::from_mode(0o700)).unwrap();
        fs::set_permissions(&file, fs::Permissions::from_mode(0o600)).unwrap();
    }
    #[cfg(windows)]
    thaw(file.parent().unwrap());
    fs::write(&file, b"tampered").unwrap();
    let e = c.rollback("example/notes").unwrap_err();
    assert!(e.contains("changed since it was installed"), "{e}");
    assert_eq!(c.get("example/notes").unwrap().active.version, "2.0.0");
    c.remove("example/notes").unwrap();
    install(&mut c, &v1, local("n")).unwrap();
    assert!(c
        .asset("example/notes", &digest(&v1), "index.html")
        .is_some());
    let file = d.store().join(digest(&v1)).join("pages/index.html");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(file.parent().unwrap(), fs::Permissions::from_mode(0o700)).unwrap();
        fs::set_permissions(&file, fs::Permissions::from_mode(0o600)).unwrap();
    }
    #[cfg(windows)]
    thaw(file.parent().unwrap());
    fs::write(&file, b"tampered").unwrap();
    assert!(c
        .asset("example/notes", &digest(&v1), "index.html")
        .is_none());
    assert!(c
        .asset("example/notes", &digest(&v1), "pluxy-extension.json")
        .is_none());
}

#[test]
fn safe_mode_lists_but_never_serves() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    let safe = Catalog::open(d, true, &NoRoots);
    let v = safe.view(&NoRoots);
    assert!(v.safe_mode && v.packages.len() == 1);
    assert!(safe
        .page("example/notes", "p")
        .unwrap_err()
        .contains("safe mode"));
    assert!(safe
        .asset("example/notes", &digest(&v1), "index.html")
        .is_none());
}

#[test]
fn a_damaged_catalog_is_moved_aside() {
    let root = temp();
    let d = dirs(&root);
    fs::create_dir_all(&d.root).unwrap();
    let originals = [b"".as_slice(), b"{first", b"{second"];
    for bytes in originals {
        fs::write(d.catalog(), bytes).unwrap();
        let c = Catalog::open(d.clone(), false, &NoRoots);
        assert!(c.warning.as_deref().is_some_and(|w| w.contains("moved")));
        assert!(c.view(&NoRoots).packages.is_empty());
        assert!(!d.catalog().exists());
    }
    let mut backups: Vec<_> = fs::read_dir(&d.root)
        .unwrap()
        .map(|e| e.unwrap())
        .filter(|e| e.file_name().to_string_lossy().starts_with(ASIDE))
        .map(|e| fs::read(e.path()).unwrap())
        .collect();
    backups.sort();
    assert_eq!(backups, originals);
}

#[cfg(unix)]
#[test]
fn colliding_catalog_backups_keep_unreadable_and_empty_files() {
    use std::os::unix::fs::PermissionsExt;
    let root = temp();
    let d = dirs(&root);
    fs::create_dir_all(&d.root).unwrap();
    fs::write(d.catalog(), b"original").unwrap();
    fs::set_permissions(d.catalog(), fs::Permissions::from_mode(0o000)).unwrap();
    let first = d.move_catalog_aside(42).unwrap();
    fs::write(d.catalog(), b"").unwrap();
    let second = d.move_catalog_aside(42).unwrap();
    fs::write(d.catalog(), b"last").unwrap();
    let third = d.move_catalog_aside(42).unwrap();
    fs::set_permissions(&first, fs::Permissions::from_mode(0o600)).unwrap();
    assert_eq!(fs::read(first).unwrap(), b"original");
    assert!(fs::read(second).unwrap().is_empty());
    assert_eq!(fs::read(third).unwrap(), b"last");
}

#[test]
fn registry_pins_reserved_ids_and_paths() {
    let root = temp();
    let d = dirs(&root);
    let reg = root.join("reg");
    fs::create_dir_all(&reg).unwrap();
    let v1 = package("example/notes", "1.0.0");
    fs::write(reg.join("n1.tar.gz"), &v1).unwrap();
    let reserved = package("pluxy/notes", "1.0.0");
    fs::write(reg.join("reserved.tar.gz"), &reserved).unwrap();
    let p = platform();
    let index = serde_json::json!({"registry_version": 0, "packages": {
        "example/notes": {"releases": [
            {"version": "2.0.0", "artifacts": {p.clone(): {"url": "n1.tar.gz", "sha256": digest(&v1), "size": v1.len()}}},
            {"version": "1.0.0", "artifacts": {p.clone(): {"url": "n1.tar.gz", "sha256": digest(&v1), "size": v1.len()}}},
            {"version": "0.9.0", "artifacts": {p.clone(): {"url": "n1.tar.gz", "sha256": "00", "size": v1.len()}}},
            {"version": "0.8.0", "artifacts": {p.clone(): {"url": "../n1.tar.gz", "sha256": digest(&v1), "size": v1.len()}}}
        ]},
        "pluxy/notes": {"releases": [{"version": "1.0.0", "artifacts": {p.clone(): {"url": "reserved.tar.gz", "sha256": digest(&reserved), "size": reserved.len()}}}]}
    }});
    fs::write(reg.join("index.json"), serde_json::to_vec(&index).unwrap()).unwrap();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "fixture", "url": reg.join("index.json")}]}))
        .unwrap(),
    )
    .unwrap();
    let offers = offers(&d, &NoRoots).unwrap();
    assert_eq!(offers[0].packages.len(), 2);
    assert!(offers[0]
        .packages
        .iter()
        .all(|o| o.refused.is_none() && o.trust == Trust::Unverified));

    let e = stage_from_registry(&d, &NoRoots, "fixture", "pluxy/notes", None).unwrap_err();
    assert!(e.contains("reserved"), "{e}");
    let e = stage_from_registry(&d, &NoRoots, "fixture", "example/notes", None).unwrap_err();
    assert!(e.contains("not example/notes 2.0.0"), "{e}");
    let e =
        stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("0.9.0")).unwrap_err();
    assert!(e.contains("not the one the registry lists"), "{e}");
    let e =
        stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("0.8.0")).unwrap_err();
    assert!(e.contains("inside the index's folder"), "{e}");
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let cand =
        stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("1.0.0")).unwrap();
    assert_eq!(cand.source.kind, "registry");
    c.commit(cand).unwrap();
    assert_eq!(c.get("example/notes").unwrap().active.sha256, digest(&v1));
}

#[test]
fn registry_without_a_version_takes_the_highest_release() {
    let root = temp();
    let d = dirs(&root);
    let reg = root.join("reg");
    fs::create_dir_all(&reg).unwrap();
    let old = package("example/notes", "1.0.0");
    let new = package("example/notes", "2.0.0");
    let beta = package("example/beta", "1.0.0-beta.2");
    fs::write(reg.join("old.tar.gz"), &old).unwrap();
    fs::write(reg.join("new.tar.gz"), &new).unwrap();
    fs::write(reg.join("beta.tar.gz"), &beta).unwrap();
    let p = platform();
    let art = |f: &str, b: &[u8]| serde_json::json!({p.clone(): {"url": f, "sha256": digest(b), "size": b.len()}});
    let index = serde_json::json!({"registry_version": 0, "packages": {
        "example/notes": {"releases": [
            {"version": "1.0.0", "artifacts": art("old.tar.gz", &old)},
            {"version": "latest", "artifacts": art("old.tar.gz", &old)},
            {"version": "3.0.0-rc.1", "artifacts": art("old.tar.gz", &old)},
            {"version": "2.0.0", "artifacts": art("new.tar.gz", &new)}
        ]},
        "example/beta": {"releases": [
            {"version": "1.0.0-beta.1", "artifacts": art("old.tar.gz", &old)},
            {"version": "1.0.0-beta.2", "artifacts": art("beta.tar.gz", &beta)}
        ]},
        "example/named": {"releases": [
            {"version": "latest", "artifacts": art("old.tar.gz", &old)}
        ]}
    }});
    fs::write(reg.join("index.json"), serde_json::to_vec(&index).unwrap()).unwrap();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "fixture", "url": reg.join("index.json")}]}))
        .unwrap(),
    )
    .unwrap();

    let offers = offers(&d, &NoRoots).unwrap();
    let versions = |id: &str| {
        offers[0]
            .packages
            .iter()
            .find(|o| o.id == id)
            .map(|o| o.versions.clone())
    };
    assert_eq!(
        versions("example/notes").unwrap(),
        ["2.0.0", "1.0.0", "3.0.0-rc.1"]
    );
    assert_eq!(
        versions("example/beta").unwrap(),
        ["1.0.0-beta.2", "1.0.0-beta.1"]
    );
    assert_eq!(versions("example/named"), None);

    let c = stage_from_registry(&d, &NoRoots, "fixture", "example/notes", None).unwrap();
    assert_eq!(c.release.version, "2.0.0");
    let c = stage_from_registry(&d, &NoRoots, "fixture", "example/beta", None).unwrap();
    assert_eq!(c.release.version, "1.0.0-beta.2");
    let c = stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("1.0.0")).unwrap();
    assert_eq!(c.release.version, "1.0.0");
    let e = stage_from_registry(&d, &NoRoots, "fixture", "example/named", None).unwrap_err();
    assert!(e.contains("lists no example/named"), "{e}");
    let e =
        stage_from_registry(&d, &NoRoots, "fixture", "example/named", Some("latest")).unwrap_err();
    assert!(!e.contains("lists no"), "{e}");
}

fn thaw(dir: &Path) {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(dir, fs::Permissions::from_mode(0o700)).unwrap();
    }
    #[cfg(windows)]
    writable(dir, true);
    for e in fs::read_dir(dir).unwrap().flatten() {
        let t = e.file_type().unwrap();
        if t.is_dir() {
            thaw(&e.path());
        } else {
            #[cfg(windows)]
            if !t.is_symlink() {
                writable(&e.path(), false);
            }
        }
    }
}

#[cfg(windows)]
fn writable(p: &Path, folder: bool) {
    use crate::private_windows::{make_private, open_for_access_list};
    make_private(&open_for_access_list(p, folder).unwrap(), folder).unwrap();
}

#[test]
fn windows_device_names_never_reach_the_store() {
    let mut refused = vec![
        "CON",
        "PRN",
        "AUX",
        "NUL",
        "con",
        "Nul",
        "aUx",
        "nul.txt",
        "NUL.tar.gz",
        "Con.json",
        "COM¹",
        "lpt³.log",
        "NUL .txt",
        "CON ",
    ];
    let numbered: Vec<String> = (1..=9)
        .flat_map(|n| [format!("COM{n}"), format!("lpt{n}"), format!("Com{n}.x")])
        .collect();
    refused.extend(numbered.iter().map(String::as_str));
    for name in refused {
        for p in [
            name.to_string(),
            format!("pages/{name}"),
            format!("{name}/index.html"),
        ] {
            assert!(!store_path(&p), "{p:?} is a store path");
        }
    }
    for name in [
        "CONSOLE",
        "console.txt",
        "nulls",
        "AUXILIARY",
        "PRNT.md",
        "COM",
        "COM0",
        "COM10",
        "LPT",
        "lpt0.x",
        "lpt10",
        "COMA",
        "xCON",
        "x.con",
        "con_x",
        ".con",
    ] {
        for p in [name.to_string(), format!("pages/{name}")] {
            assert!(store_path(&p), "{p:?} is not a store path");
        }
    }

    let root = temp();
    let d = dirs(&root);
    let m = manifest("example/w", "1", Value::Null);
    let a = archive(&[
        ("pluxy-extension.json", &m),
        ("pages/index.html", b"x"),
        ("pages/NUL.txt", b"x"),
    ]);
    let e = stage(&d, &a, local("w"), None, &NoRoots).unwrap_err();
    assert!(e.contains("Windows cannot hold"), "{e}");
    let a = archive(&[
        ("pluxy-extension.json", &m),
        ("pages/index.html", b"x"),
        ("pages/CONSOLE.txt", b"x"),
    ]);
    stage(&d, &a, local("w"), None, &NoRoots).unwrap();
}

#[test]
fn names_with_a_drive_or_stream_never_reach_the_store() {
    let root = temp();
    let d = dirs(&root);
    let m = manifest("example/w", "1", Value::Null);
    for name in ["C:/x", "C:x", "pages/index.html:stream"] {
        let a = archive(&[
            ("pluxy-extension.json", &m),
            ("pages/index.html", b"x"),
            (name, b"x"),
        ]);
        let e = stage(&d, &a, local("w"), None, &NoRoots).unwrap_err();
        assert!(
            e.contains("Windows cannot hold") || e.contains("not a plain relative path"),
            "{name}: {e}"
        );
    }
    let mut b = tar::Builder::new(Vec::new());
    let mut h = tar::Header::new_gnu();
    h.set_size(m.len() as u64);
    h.set_mode(0o644);
    h.set_path("pluxy-extension.json").unwrap();
    h.set_cksum();
    b.append(&h, m.as_slice()).unwrap();
    let mut h = tar::Header::new_gnu();
    h.set_entry_type(tar::EntryType::Directory);
    h.set_size(0);
    h.set_mode(0o755);
    h.as_old_mut().name[..2].copy_from_slice(b"D:");
    h.set_cksum();
    b.append(&h, std::io::empty()).unwrap();
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(&b.into_inner().unwrap()).unwrap();
    let e = stage(&d, &gz.finish().unwrap(), local("w"), None, &NoRoots).unwrap_err();
    assert!(
        e.contains("Windows cannot hold") || e.contains("not a plain relative path"),
        "{e}"
    );
    let ui = serde_json::json!({"ui": {"version": 0, "dir": "C:/pages",
        "pages": [{"id": "p", "title": "P", "short": "P", "path": "index.html"}]}});
    let a = archive(&[
        ("pluxy-extension.json", &manifest("example/w", "1", ui)),
        ("pages/index.html", b"x"),
    ]);
    let e = stage(&d, &a, local("w"), None, &NoRoots).unwrap_err();
    assert!(e.contains("must be a folder inside the package"), "{e}");
    stage(&d, &package("example/w", "1"), local("w"), None, &NoRoots).unwrap();
}

#[test]
fn page_files_with_spaces_and_unicode_are_served_at_their_address() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let name = "my page #1 é.html";
    let ui = serde_json::json!({"ui": {"version": 0, "dir": "pages",
        "pages": [{"id": "p", "title": "P", "short": "P", "path": name}]}});
    let m = manifest("example/notes", "1", ui);
    let file = format!("pages/{name}");
    let a = archive(&[("pluxy-extension.json", &m), (&file, b"hello")]);
    install(&mut c, &a, local("n")).unwrap();
    let (page, folder, _) = c.page("example/notes", "p").unwrap();
    let u = url::Url::parse(&page).unwrap();
    assert!(u.fragment().is_none() && u.query().is_none(), "{page}");
    let (id, sha, got) = asset_request(&folder, u.path()).unwrap();
    assert_eq!(
        (id.as_str(), sha.as_str(), got.as_str()),
        ("example/notes", digest(&a).as_str(), name)
    );
    assert_eq!(c.asset(&id, &sha, &got).unwrap().0, b"hello");
    let base = url::Url::parse(&folder).unwrap().path().to_string();
    for bad in [
        "a%2Fb.html",
        "a%5Cb.html",
        "a%00.html",
        "a%zz.html",
        "%C3.html",
    ] {
        assert!(
            asset_request(&folder, &format!("{base}{bad}")).is_none(),
            "{bad}"
        );
    }
    assert!(asset_request(&folder, "/example/notes/other/index.html").is_none());
}

#[test]
fn go_platform_names() {
    assert_eq!(go_platform("macos", "aarch64"), "darwin/arm64");
    assert_eq!(go_platform("linux", "x86_64"), "linux/amd64");
    assert_eq!(go_platform("windows", "x86"), "windows/386");
}

#[cfg(unix)]
#[test]
fn installed_releases_are_read_only_to_their_top_folder() {
    use std::os::unix::fs::PermissionsExt;
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = archive(&[
        (
            "pluxy-extension.json",
            &manifest("example/notes", "1", Value::Null),
        ),
        ("pages/index.html", b"x"),
    ]);
    install(&mut c, &v1, local("n")).unwrap();
    let release = d.store().join(digest(&v1));
    let mut seen = 0;
    let mut todo = vec![release.clone()];
    while let Some(p) = todo.pop() {
        let m = fs::symlink_metadata(&p).unwrap();
        assert_eq!(
            m.permissions().mode() & 0o222,
            0,
            "{} is writable",
            p.display()
        );
        seen += 1;
        if m.is_dir() {
            todo.extend(fs::read_dir(&p).unwrap().flatten().map(|e| e.path()));
        }
    }
    assert_eq!(seen, 4);
}

#[test]
fn a_catalog_that_cannot_be_read_keeps_the_store() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    drop(c);
    fs::write(d.catalog(), b"{not json").unwrap();
    let c = Catalog::open(d.clone(), false, &NoRoots);
    assert!(
        c.warning.as_deref().is_some_and(|w| w.contains("moved")),
        "{:?}",
        c.warning
    );
    assert!(c.view(&NoRoots).packages.is_empty());
    assert_eq!(store_names(&d), BTreeSet::from([digest(&v1)]));
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    assert!(
        c.warning.as_deref().is_some_and(|w| w.contains("kept at")),
        "{:?}",
        c.warning
    );
    install(&mut c, &package("example/other", "1"), local("o")).unwrap();
    c.remove("example/other").unwrap();
    assert!(store_names(&d).contains(&digest(&v1)));

    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    install(&mut c, &v1, local("n")).unwrap();
    drop(c);
    fs::remove_file(d.catalog()).unwrap();
    fs::create_dir(d.catalog()).unwrap();
    let c = Catalog::open(d.clone(), false, &NoRoots);
    assert!(c.warning.is_some());
    assert_eq!(store_names(&d), BTreeSet::from([digest(&v1)]));
}

#[cfg(unix)]
#[test]
fn a_catalog_that_cannot_be_moved_aside_is_not_replaced() {
    use std::os::unix::fs::PermissionsExt;
    if unsafe { libc::geteuid() } == 0 {
        return;
    }
    let root = temp();
    let d = dirs(&root);
    fs::create_dir_all(&d.root).unwrap();
    fs::write(d.catalog(), b"{not json").unwrap();
    fs::set_permissions(&d.root, fs::Permissions::from_mode(0o500)).unwrap();
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    assert!(
        c.warning
            .as_deref()
            .is_some_and(|w| w.contains("can be changed")),
        "{:?}",
        c.warning
    );
    fs::set_permissions(&d.root, fs::Permissions::from_mode(0o700)).unwrap();
    let e = install(&mut c, &package("example/notes", "1"), local("n")).unwrap_err();
    assert!(e.contains("can be changed"), "{e}");
    assert_eq!(fs::read(d.catalog()).unwrap(), b"{not json");
}

#[test]
fn a_damaged_release_folder_is_replaced_when_installed_again() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    install(&mut c, &package("example/notes", "2.0.0"), local("n")).unwrap();
    let release = d.store().join(digest(&v1));
    thaw(&release);
    let file = release.join("pages/index.html");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&file, fs::Permissions::from_mode(0o600)).unwrap();
    }
    fs::write(&file, b"tampered").unwrap();
    install(&mut c, &v1, local("n")).unwrap();
    assert_eq!(
        c.asset("example/notes", &digest(&v1), "index.html")
            .unwrap()
            .0,
        b"<p>1.0.0"
    );
}

#[test]
fn a_local_package_updates_from_a_file_of_another_name() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    install(
        &mut c,
        &package("example/notes", "1.0.0"),
        local("notes-1.0.0.tar.gz"),
    )
    .unwrap();
    install(
        &mut c,
        &package("example/notes", "2.0.0"),
        local("notes-2.0.0.tar.gz"),
    )
    .unwrap();
    let p = c.get("example/notes").unwrap();
    assert_eq!(p.active.version, "2.0.0");
    assert_eq!(p.source, local("notes-2.0.0.tar.gz"));
    let e = install(
        &mut c,
        &package("example/notes", "3.0.0"),
        registry("r", "/a/index.json"),
    )
    .unwrap_err();
    assert!(e.contains("remove it first"), "{e}");
    install(
        &mut c,
        &package("example/reg", "1"),
        registry("r", "/a/index.json"),
    )
    .unwrap();
    let e = install(
        &mut c,
        &package("example/reg", "2"),
        registry("r", "/b/index.json"),
    )
    .unwrap_err();
    assert!(e.contains("remove it first"), "{e}");
    install(
        &mut c,
        &package("example/reg", "2"),
        registry("r", "/a/index.json"),
    )
    .unwrap();
}

#[cfg(unix)]
#[test]
fn folders_that_cannot_be_deleted_are_reported() {
    use std::os::unix::fs::PermissionsExt;
    if unsafe { libc::geteuid() } == 0 {
        return;
    }
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    assert!(c.take_cleanup().is_none());
    fs::set_permissions(d.store(), fs::Permissions::from_mode(0o500)).unwrap();
    c.remove("example/notes").unwrap();
    assert!(c.get("example/notes").is_none());
    let left = c.take_cleanup().unwrap();
    assert!(left.contains(&digest(&v1)), "{left}");
    assert!(c.take_cleanup().is_none());
    fs::set_permissions(d.store(), fs::Permissions::from_mode(0o700)).unwrap();
    assert_eq!(store_names(&d), BTreeSet::from([digest(&v1)]));
}

#[cfg(unix)]
#[test]
fn registry_files_must_be_regular_files_in_the_index_folder() {
    let root = temp();
    let d = dirs(&root);
    let reg = root.join("reg");
    fs::create_dir_all(&reg).unwrap();
    let v1 = package("example/notes", "1.0.0");
    let mkfifo = |p: &Path| {
        let c = std::ffi::CString::new(p.to_str().unwrap()).unwrap();
        assert_eq!(unsafe { libc::mkfifo(c.as_ptr(), 0o600) }, 0);
    };
    mkfifo(&reg.join("fifo.tar.gz"));
    fs::write(root.join("outside.tar.gz"), &v1).unwrap();
    std::os::unix::fs::symlink(root.join("outside.tar.gz"), reg.join("link.tar.gz")).unwrap();
    std::os::unix::fs::symlink(&root, reg.join("sub")).unwrap();
    fs::create_dir(reg.join("pkgs")).unwrap();
    fs::write(reg.join("pkgs/n1.tar.gz"), &v1).unwrap();
    let p = platform();
    let art = |url: &str| serde_json::json!({p.clone(): {"url": url, "sha256": digest(&v1), "size": v1.len()}});
    let index = serde_json::json!({"registry_version": 0, "packages": {
        "example/notes": {"releases": [
            {"version": "3.0.0", "artifacts": art("fifo.tar.gz")},
            {"version": "2.0.0", "artifacts": art("link.tar.gz")},
            {"version": "1.5.0", "artifacts": art("sub/outside.tar.gz")},
            {"version": "1.0.0", "artifacts": art("pkgs/n1.tar.gz")}
        ]}
    }});
    fs::write(reg.join("index.json"), serde_json::to_vec(&index).unwrap()).unwrap();
    mkfifo(&reg.join("fifo.json"));
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "fixture", "url": reg.join("index.json")},
            {"name": "fifo", "url": reg.join("fifo.json")}]}))
        .unwrap(),
    )
    .unwrap();
    let within = |f: Box<dyn FnOnce() -> String + Send>| {
        let (tx, rx) = std::sync::mpsc::channel();
        std::thread::spawn(move || tx.send(f()));
        rx.recv_timeout(Duration::from_secs(10))
            .expect("a FIFO was waited on")
    };
    let dd = d.clone();
    let e = within(Box::new(move || {
        stage_from_registry(&dd, &NoRoots, "fixture", "example/notes", Some("3.0.0")).unwrap_err()
    }));
    assert!(e.contains("not a regular file"), "{e}");
    let dd = d.clone();
    let e = within(Box::new(move || {
        offers(&dd, &NoRoots).unwrap()[1]
            .error
            .clone()
            .unwrap_or_default()
    }));
    assert!(e.contains("not a regular file"), "{e}");
    for v in ["2.0.0", "1.5.0"] {
        let e = stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some(v)).unwrap_err();
        assert!(
            e.contains("not a file inside the index's folder"),
            "{v}: {e}"
        );
    }
    stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("1.0.0")).unwrap();
}

#[cfg(unix)]
#[test]
fn a_catalog_folder_that_cannot_be_listed_keeps_the_store() {
    use std::os::unix::fs::PermissionsExt;
    if unsafe { libc::geteuid() } == 0 {
        return;
    }
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    drop(c);
    fs::write(d.catalog(), b"{not json").unwrap();
    fs::set_permissions(&d.root, fs::Permissions::from_mode(0o300)).unwrap();
    let c = Catalog::open(d.clone(), false, &NoRoots);
    fs::set_permissions(&d.root, fs::Permissions::from_mode(0o700)).unwrap();
    assert!(
        c.warning.as_deref().is_some_and(|w| w.contains("moved")),
        "{:?}",
        c.warning
    );
    assert_eq!(store_names(&d), BTreeSet::from([digest(&v1)]));
}

#[cfg(unix)]
#[test]
fn a_store_that_cannot_be_listed_is_reported() {
    use std::os::unix::fs::PermissionsExt;
    if unsafe { libc::geteuid() } == 0 {
        return;
    }
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    install(&mut c, &package("example/notes", "1.0.0"), local("n")).unwrap();
    fs::set_permissions(d.store(), fs::Permissions::from_mode(0o300)).unwrap();
    c.remove("example/notes").unwrap();
    fs::set_permissions(d.store(), fs::Permissions::from_mode(0o700)).unwrap();
    let left = c.take_cleanup().unwrap_or_default();
    assert!(
        left.contains("could not list") && left.contains("store"),
        "{left:?}"
    );
}

#[test]
fn registry_signatures_are_checked_before_unpacking_and_kept() {
    use ed25519_dalek::{Signer, SigningKey};
    let root = temp();
    let d = dirs(&root);
    let reg = root.join("reg");
    fs::create_dir_all(&reg).unwrap();
    let m = manifest(
        "example/files",
        "1.0.0",
        serde_json::json!({"resources": [{"id": "config", "kind": "file", "operations": ["read"]}]}),
    );
    let v1 = archive(&[("pluxy-extension.json", &m), ("pages/index.html", b"<p>1")]);
    fs::write(reg.join("f1.tar.gz"), &v1).unwrap();
    let mut seed = [0u8; 32];
    getrandom::fill(&mut seed).unwrap();
    let key = SigningKey::from_bytes(&seed);
    let public = hex(key.verifying_key().as_bytes());
    let p = platform();
    let descriptor = |version: &str, sha: &str| {
        format!(
            r#"{{"id":"example/files","version":"{version}","tier":"web","platform":"{p}","size":{},"sha256":"{sha}"}}"#,
            v1.len()
        )
    };
    let signed = |desc: &str| {
        serde_json::json!({"url": "f1.tar.gz", "sha256": digest(&v1), "size": v1.len(),
            "key_id": "k1", "public_key": public, "descriptor": desc,
            "signature": hex(&key.sign(desc.as_bytes()).to_bytes())})
    };
    let good = descriptor("1.0.0", &digest(&v1));
    let mut tampered = signed(&good);
    tampered["descriptor"] = serde_json::json!(good.replace("\"size\"", " \"size\""));
    let mut partial = signed(&good);
    partial.as_object_mut().unwrap().remove("signature");
    let mut bad_key = signed(&good);
    bad_key["key_id"] = serde_json::json!("k 1");
    let other_digest = descriptor("1.0.0", &"0".repeat(64));
    let index = serde_json::json!({"registry_version": 0, "packages": {
        "example/files": {"releases": [
            {"version": "1.6.0", "artifacts": {p.clone(): bad_key}},
            {"version": "1.5.0", "artifacts": {p.clone(): signed(&other_digest)}},
            {"version": "1.4.0", "artifacts": {p.clone(): signed(&descriptor("1.4.0", &digest(&v1)))}},
            {"version": "1.3.0", "artifacts": {p.clone(): signed(&good)}},
            {"version": "1.2.0", "artifacts": {p.clone(): partial}},
            {"version": "1.1.0", "artifacts": {p.clone(): tampered}},
            {"version": "1.0.0", "artifacts": {p.clone(): signed(&good)}}
        ]}
    }});
    fs::write(reg.join("index.json"), serde_json::to_vec(&index).unwrap()).unwrap();
    let url = reg.join("index.json").display().to_string();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "fixture", "url": url}]}))
        .unwrap(),
    )
    .unwrap();
    for (v, says) in [
        ("1.6.0", "key_id is not valid"),
        ("1.5.0", "does not hold"),
        ("1.4.0", "not example/files 1.4.0"),
        ("1.3.0", "another package, version or tier"),
        ("1.2.0", "part of a signature"),
        ("1.1.0", "invalid descriptor signature"),
    ] {
        let e = stage_from_registry(&d, &NoRoots, "fixture", "example/files", Some(v)).unwrap_err();
        assert!(e.contains(says), "{v}: {e}");
    }
    let mut cat = Catalog::open(d.clone(), false, &NoRoots);
    let c = stage_from_registry(&d, &NoRoots, "fixture", "example/files", Some("1.0.0")).unwrap();
    let s = c.release.signed.clone().unwrap();
    assert_eq!(
        (
            s.publisher.as_str(),
            s.key_id.as_str(),
            s.public_key.as_str(),
            s.source.as_str(),
            s.descriptor.as_str()
        ),
        (
            "example",
            "k1",
            public.as_str(),
            url.as_str(),
            good.as_str()
        )
    );
    assert_eq!(c.release.declared[0].id, "config");
    cat.commit(c).unwrap();
    let f = cat.facts("example/files", &NoRoots).unwrap();
    assert_eq!(f.source.as_deref(), Some(url.as_str()));
    assert_eq!(f.signed, Some(s.clone()));
    let v = cat.view_with(&NoRoots, &|x| x == &s);
    assert!(v.packages[0].active.signer.as_ref().unwrap().approved);
    let unapproved = cat.view(&NoRoots);
    assert!(
        !unapproved.packages[0]
            .active
            .signer
            .as_ref()
            .unwrap()
            .approved
    );
    let again = Catalog::open(d.clone(), false, &NoRoots);
    assert_eq!(
        again.facts("example/files", &NoRoots).unwrap().signed,
        Some(s)
    );
}

struct TestRoots {
    publisher: String,
    source: String,
    key_id: String,
    key: ed25519_dalek::VerifyingKey,
}
impl crate::artifact::PublisherKeys for TestRoots {
    fn publisher_key(
        &self,
        source: &str,
        key_id: &str,
        publisher: &str,
    ) -> Result<ed25519_dalek::VerifyingKey, String> {
        if (source, key_id, publisher) == (&self.source, &self.key_id, &self.publisher) {
            Ok(self.key)
        } else {
            Err("unknown publisher key or changed source".into())
        }
    }
}
impl Roots for TestRoots {
    fn configured(&self) -> bool {
        true
    }
    fn curated(&self, source: &str) -> bool {
        source == self.source
    }
    fn reserved(&self, publisher: &str) -> bool {
        publisher == self.publisher
    }
}

fn signing_key() -> ed25519_dalek::SigningKey {
    let mut seed = [0u8; 32];
    getrandom::fill(&mut seed).unwrap();
    ed25519_dalek::SigningKey::from_bytes(&seed)
}

fn blob() -> Vec<u8> {
    (0..200 * 1024u32)
        .map(|i| (i.wrapping_mul(2_654_435_761) >> 24) as u8)
        .collect()
}

const TOOL: &str = if cfg!(windows) {
    "bin/tool.exe"
} else {
    "bin/tool"
};

fn tool_bytes(tag: &str) -> Vec<u8> {
    if cfg!(windows) {
        format!("MZ {tag}\n").into_bytes()
    } else {
        format!("#!/bin/sh\n# {tag}\n").into_bytes()
    }
}

fn tool_in(dir: &Path) -> PathBuf {
    TOOL.split('/').fold(dir.to_path_buf(), |p, s| p.join(s))
}

fn native_package(id: &str, version: &str) -> Vec<u8> {
    native_package_state(
        id,
        version,
        serde_json::json!({"version": 0, "readable_versions": [0]}),
    )
}

fn native_package_state(id: &str, version: &str, state: Value) -> Vec<u8> {
    native_archive(id, version, state, TOOL, &tool_bytes(version))
}

fn native_archive(id: &str, version: &str, state: Value, program: &str, bytes: &[u8]) -> Vec<u8> {
    let m = serde_json::to_vec(&serde_json::json!({
        "manifest_version": 1, "id": id, "version": version,
        "app": {"version": 0, "tier": "native", "host_versions": [0],
            "programs": {platform(): program},
            "operations": [{"id": "inspect", "description": "Report its state",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}],
            "state": state}
    }))
    .unwrap();
    let blob = blob();
    let mut b = tar::Builder::new(Vec::new());
    for (name, data, mode) in [
        ("pluxy-extension.json", m.as_slice(), 0o644),
        ("data/blob", blob.as_slice(), 0o644),
        (program, bytes, 0o755),
    ] {
        let mut h = tar::Header::new_gnu();
        h.set_path(name).unwrap();
        h.set_size(data.len() as u64);
        h.set_mode(mode);
        h.set_entry_type(tar::EntryType::Regular);
        h.set_cksum();
        b.append(&h, data).unwrap();
    }
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(&b.into_inner().unwrap()).unwrap();
    gz.finish().unwrap()
}

fn signed_artifact(
    file: &str,
    bytes: &[u8],
    signed: Option<(&ed25519_dalek::SigningKey, &str, &str)>,
) -> Value {
    signed_artifact_as(file, bytes, signed, "native")
}

fn signed_artifact_as(
    file: &str,
    bytes: &[u8],
    signed: Option<(&ed25519_dalek::SigningKey, &str, &str)>,
    tier: &str,
) -> Value {
    use ed25519_dalek::Signer;
    let mut a = serde_json::json!({"url": file, "sha256": digest(bytes), "size": bytes.len()});
    if let Some((key, id, version)) = signed {
        let descriptor = serde_json::to_string(&serde_json::json!({
            "id": id, "version": version, "tier": tier, "platform": platform(),
            "size": bytes.len(), "sha256": digest(bytes)}))
        .unwrap();
        a["key_id"] = "k1".into();
        a["public_key"] = hex(key.verifying_key().as_bytes()).into();
        a["signature"] = hex(&key.sign(descriptor.as_bytes()).to_bytes()).into();
        a["descriptor"] = descriptor.into();
    }
    a
}

fn native_fixture(root: &Path) -> (Dirs, TestRoots) {
    let d = dirs(root);
    let reg = root.join("reg");
    fs::create_dir_all(&reg).unwrap();
    let key = signing_key();
    let other_key = signing_key();
    let v1 = native_package("pluxy/tool", "1.0.0");
    let v2 = native_package("pluxy/tool", "1.1.0");
    let v3 = native_package_state(
        "pluxy/tool",
        "2.0.0",
        serde_json::json!({"version": 1, "readable_versions": [0, 1]}),
    );
    let unsigned = native_package("pluxy/unsigned", "1.0.0");
    let forged = native_package("pluxy/forged", "1.0.0");
    let renamed = native_package("pluxy/renamed", "1.0.0");
    let lookalike = native_package("example/native", "1.0.0");
    let partial = native_package("pluxy/partial", "1.0.0");
    let wrong_key = native_package("pluxy/wrongkey", "1.0.0");
    let signed_page = package("example/signedpage", "1.0.0");
    let bad_key = native_package("pluxy/badkey", "1.0.0");
    let long_key = native_package("pluxy/longkey", "1.0.0");
    let web_desc = package("pluxy/webdesc", "1.0.0");
    let signed_native = native_package("example/signednative", "1.0.0");
    let web_native = native_package("example/webnative", "1.0.0");
    let script = native_archive(
        "pluxy/script",
        "1.0.0",
        serde_json::json!({"version": 0, "readable_versions": [0]}),
        "bin/tool",
        b"#!/bin/sh\n",
    );
    for (f, b) in [
        ("script", &script),
        ("badkey", &bad_key),
        ("longkey", &long_key),
        ("webdesc", &web_desc),
        ("partial", &partial),
        ("wrongkey", &wrong_key),
        ("signedpage", &signed_page),
        ("v1", &v1),
        ("v2", &v2),
        ("v3", &v3),
        ("unsigned", &unsigned),
        ("forged", &forged),
        ("renamed", &renamed),
        ("lookalike", &lookalike),
        ("signednative", &signed_native),
        ("webnative", &web_native),
    ] {
        fs::write(reg.join(f), b).unwrap();
    }
    let p = platform();
    let one = |a: Value| serde_json::json!({"releases": [{"version": "1.0.0", "artifacts": {p.clone(): a}}]});
    let tool = serde_json::json!({"releases": [
        {"version": "1.1.0", "artifacts": {p.clone(): signed_artifact("v2", &v2, Some((&key, "pluxy/tool", "1.1.0")))}},
        {"version": "1.0.0", "artifacts": {p.clone(): signed_artifact("v1", &v1, Some((&key, "pluxy/tool", "1.0.0")))}},
        {"version": "2.0.0", "artifacts": {p.clone(): signed_artifact("v3", &v3, Some((&key, "pluxy/tool", "2.0.0")))}}
    ]});
    let mut forged_entry = signed_artifact(
        "forged",
        &forged,
        Some((&other_key, "pluxy/forged", "1.0.0")),
    );
    forged_entry["public_key"] = hex(key.verifying_key().as_bytes()).into();
    let mut part = signed_artifact("partial", &partial, Some((&key, "pluxy/partial", "1.0.0")));
    part.as_object_mut().unwrap().remove("public_key");
    let mut wrong = signed_artifact(
        "wrongkey",
        &wrong_key,
        Some((&key, "pluxy/wrongkey", "1.0.0")),
    );
    wrong["public_key"] = hex(other_key.verifying_key().as_bytes()).into();
    let page_signed = signed_artifact_as(
        "signedpage",
        &signed_page,
        Some((&other_key, "example/signedpage", "1.0.0")),
        "web",
    );
    let mut page_part = page_signed.clone();
    page_part.as_object_mut().unwrap().remove("descriptor");
    let mut bad = signed_artifact("badkey", &bad_key, Some((&key, "pluxy/badkey", "1.0.0")));
    bad["key_id"] = "a/b".into();
    let mut long = signed_artifact("longkey", &long_key, Some((&key, "pluxy/longkey", "1.0.0")));
    long["key_id"] = "k".repeat(65).into();
    let web = signed_artifact_as(
        "webdesc",
        &web_desc,
        Some((&key, "pluxy/webdesc", "1.0.0")),
        "web",
    );
    let curated = serde_json::json!({"registry_version": 0, "packages": {
        "pluxy/badkey": one(bad),
        "pluxy/longkey": one(long),
        "pluxy/webdesc": one(web),
        "pluxy/partial": one(part),
        "pluxy/wrongkey": one(wrong),
        "example/signedpage": one(page_signed.clone()),
        "pluxy/tool": tool,
        "pluxy/unsigned": one(signed_artifact("unsigned", &unsigned, None)),
        "pluxy/forged": one(forged_entry),
        "pluxy/renamed": one(signed_artifact("renamed", &renamed, Some((&key, "pluxy/renamed", "2.0.0")))),
        "example/native": one(signed_artifact("lookalike", &lookalike, None)),
        "pluxy/script": one(signed_artifact("script", &script, Some((&key, "pluxy/script", "1.0.0")))),
    }});
    let native_signed = signed_artifact(
        "signednative",
        &signed_native,
        Some((&other_key, "example/signednative", "1.0.0")),
    );
    let native_as_web = signed_artifact_as(
        "webnative",
        &web_native,
        Some((&other_key, "example/webnative", "1.0.0")),
        "web",
    );
    let other = serde_json::json!({"registry_version": 0, "packages": {"pluxy/tool": tool,
        "example/signedpage": one(page_signed), "example/partial": one(page_part),
        "example/signednative": one(native_signed), "example/webnative": one(native_as_web),
        "example/native": one(signed_artifact("lookalike", &lookalike, None))}});
    fs::write(
        reg.join("curated.json"),
        serde_json::to_vec(&curated).unwrap(),
    )
    .unwrap();
    fs::write(reg.join("other.json"), serde_json::to_vec(&other).unwrap()).unwrap();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "curated", "url": reg.join("curated.json")},
            {"name": "other", "url": reg.join("other.json")}]}))
        .unwrap(),
    )
    .unwrap();
    let roots = TestRoots {
        publisher: "pluxy".into(),
        source: reg.join("curated.json").display().to_string(),
        key_id: "k1".into(),
        key: key.verifying_key(),
    };
    (d, roots)
}

#[test]
fn a_native_tool_is_verified_only_with_a_curated_signature_and_unverified_otherwise() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let refused = |registry: &str, id: &str, roots: &dyn Roots| {
        stage_from_registry(&d, roots, registry, id, Some("1.0.0"))
            .err()
            .unwrap_or_else(|| panic!("{registry} {id} was staged"))
    };
    let unverified = |registry: &str, id: &str, roots: &dyn Roots| {
        let c = stage_from_registry(&d, roots, registry, id, Some("1.0.0"))
            .unwrap_or_else(|e| panic!("{registry} {id}: {e}"));
        assert_eq!(
            (c.release.tier.as_str(), c.release.signed.is_none()),
            ("native", true),
            "{registry} {id}"
        );
        remove_tree(&c.staged).unwrap();
    };
    unverified("other", "pluxy/tool", &roots);
    unverified("other", "example/native", &roots);
    unverified("curated", "example/native", &roots);
    let e = refused("curated", "pluxy/unsigned", &roots);
    assert!(e.contains("needs a curated first-party signature"), "{e}");
    let e = refused("curated", "pluxy/forged", &roots);
    assert!(e.contains("invalid descriptor signature"), "{e}");
    let e = refused("curated", "pluxy/renamed", &roots);
    assert!(e.contains("names pluxy/renamed 2.0.0"), "{e}");
    let e = refused("curated", "pluxy/partial", &roots);
    assert!(e.contains("part of a signature"), "{e}");
    let e = refused("other", "example/partial", &roots);
    assert!(e.contains("part of a signature"), "{e}");
    let e = refused("curated", "pluxy/wrongkey", &roots);
    assert!(e.contains("not the key its root names"), "{e}");
    for id in ["pluxy/badkey", "pluxy/longkey"] {
        let e = refused("curated", id, &roots);
        assert!(e.contains("key_id is not valid"), "{id}: {e}");
    }
    {
        let mut c = Catalog::open(d.clone(), false, &roots);
        c.commit(
            stage_from_registry(&d, &roots, "curated", "pluxy/webdesc", Some("1.0.0")).unwrap(),
        )
        .unwrap();
        let p = c.get("pluxy/webdesc").unwrap();
        assert!(p.enabled && p.active.signed.is_some(), "{p:?}");
        let v = c.view(&roots);
        assert_eq!(v.packages[0].trust, Trust::Verified);
        assert!(!v.packages[0].active.signer.as_ref().unwrap().access);
        assert!(c.facts("pluxy/webdesc", &roots).unwrap().signed.is_none());
        assert!(c.set_enabled("pluxy/webdesc", true, &NoRoots).is_err());
        c.remove("pluxy/webdesc").unwrap();
    }
    let e = refused("curated", "example/signedpage", &roots);
    assert!(e.contains("unknown publisher key"), "{e}");
    let listed = offers(&d, &roots).unwrap();
    let refusals = |name: &str| -> BTreeSet<String> {
        listed
            .iter()
            .find(|r| r.name == name)
            .unwrap()
            .packages
            .iter()
            .filter(|o| o.refused.is_some())
            .map(|o| o.id.clone())
            .collect()
    };
    let set = |ids: &[&str]| ids.iter().map(|s| s.to_string()).collect::<BTreeSet<_>>();
    assert_eq!(
        refusals("curated"),
        set(&[
            "example/signedpage",
            "pluxy/badkey",
            "pluxy/forged",
            "pluxy/longkey",
            "pluxy/partial",
            "pluxy/renamed",
            "pluxy/unsigned",
            "pluxy/wrongkey"
        ])
    );
    assert_eq!(refusals("other"), set(&["example/partial"]));
    let trust = |name: &str, id: &str| {
        listed
            .iter()
            .find(|r| r.name == name)
            .unwrap()
            .packages
            .iter()
            .find(|o| o.id == id)
            .unwrap()
            .trust
    };
    assert_eq!(trust("curated", "pluxy/tool"), Trust::Verified);
    assert_eq!(trust("other", "pluxy/tool"), Trust::Unverified);
    {
        let registry = "other";
        let mut c = Catalog::open(d.clone(), false, &roots);
        c.commit(stage_from_registry(&d, &roots, registry, "example/signedpage", None).unwrap())
            .unwrap();
        let p = c.get("example/signedpage").unwrap();
        let s = p.active.signed.clone().unwrap();
        let index = root.join("reg").join(format!("{registry}.json"));
        assert_eq!(
            (s.publisher.as_str(), s.key_id.as_str(), s.source.as_str()),
            ("example", "k1", index.display().to_string().as_str()),
            "{registry}"
        );
        assert_ne!(s.public_key, hex(roots.key.as_bytes()));
        assert_eq!(c.view(&roots).packages[0].trust, Trust::Unverified);
        assert!(p.curated_signature("example/signedpage", &roots).is_err());
        assert_eq!(
            c.facts("example/signedpage", &roots).unwrap().signed,
            Some(s)
        );
        let reserving = TestRoots {
            publisher: "example".into(),
            source: roots.source.clone(),
            key_id: "k1".into(),
            key: roots.key,
        };
        assert!(c
            .facts("example/signedpage", &reserving)
            .unwrap()
            .signed
            .is_none());
        let shown = |roots: &dyn Roots| {
            c.view(roots).packages[0]
                .active
                .signer
                .as_ref()
                .map(|s| s.access)
        };
        assert_eq!(shown(&roots), Some(true));
        assert_eq!(shown(&reserving), Some(false));
        c.remove("example/signedpage").unwrap();
    }
    unverified("other", "example/signednative", &roots);
    let e = refused("other", "example/webnative", &roots);
    assert!(
        e.contains("signs it as a web package, but it is a native tool"),
        "{e}"
    );
    unverified("curated", "pluxy/tool", &NoRoots);
    let bytes = fs::read(root.join("reg").join("v1")).unwrap();
    let c = stage(&d, &bytes, local("v1"), None, &roots).unwrap();
    assert_eq!(
        (c.release.tier.as_str(), c.release.signed.is_none()),
        ("native", true)
    );
    remove_tree(&c.staged).unwrap();
    let acme = TestRoots {
        publisher: "acme".into(),
        ..native_fixture(&root.join("acme")).1
    };
    let e = stage(&d, &package("acme/page", "1"), local("p"), None, &acme)
        .err()
        .unwrap();
    assert!(e.contains("reserved"), "{e}");
    stage(&d, &package("example/page", "1"), local("p"), None, &acme).unwrap();
    assert!(store_names(&d).is_empty());

    let mut c = Catalog::open(d.clone(), false, &roots);
    c.commit(stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some("1.0.0")).unwrap())
        .unwrap();
    let v = c.view(&roots);
    let p = v.packages.iter().find(|p| p.id == "pluxy/tool").unwrap();
    assert_eq!(
        (p.trust, p.tier.as_str(), p.enabled, p.authorized),
        (Trust::Verified, "native", false, false)
    );
    let signer = p.active.signer.as_ref().unwrap();
    assert_eq!(
        (signer.publisher.as_str(), signer.key_id.as_str()),
        ("pluxy", "k1")
    );
    let v = c.view(&NoRoots);
    assert_eq!(v.packages[0].trust, Trust::Unverified);
    let e = c.admitted("pluxy/tool", &roots).unwrap_err();
    assert!(e.contains("disabled"), "{e}");
    let version = |d: &Dirs| {
        serde_json::from_slice::<Value>(&fs::read(d.catalog()).unwrap()).unwrap()["version"].clone()
    };
    assert_eq!(version(&d), 1);
    assert!(Catalog::open(d.clone(), false, &roots)
        .get("pluxy/tool")
        .is_some());
    install(&mut c, &package("example/page", "1"), local("p")).unwrap();
    c.remove("pluxy/tool").unwrap();
    assert_eq!(version(&d), 0);
    c.commit(stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some("1.0.0")).unwrap())
        .unwrap();
    let e = c.set_enabled("pluxy/tool", true, &roots).unwrap_err();
    assert!(e.contains("native confirmation"), "{e}");
}

fn candidate(c: &Catalog, id: &str, roots: &dyn Roots) -> Result<Admitted, String> {
    let (a, tree) = c.native_candidate_record(id, roots)?;
    admission::verify_tree(&a.dir, &tree)?;
    Ok(a)
}

#[test]
fn admission_is_confirmed_per_release_and_checked_each_time() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let mut c = Catalog::open(d.clone(), false, &roots);
    let install = |c: &mut Catalog, v: &str| {
        c.commit(stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some(v)).unwrap())
    };
    install(&mut c, "1.0.0").unwrap();
    let sha = c.get("pluxy/tool").unwrap().active.sha256.clone();
    assert!(c.get("pluxy/tool").unwrap().active.signed.is_some());
    assert!(c.facts("pluxy/tool", &roots).unwrap().signed.is_none());
    let v = c.view(&roots);
    assert!(!v.packages[0].active.signer.as_ref().unwrap().access);

    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    let dir = d.store().join(&sha);
    assert_eq!(
        (&a.sha256, &a.dir, &a.program),
        (&sha, &dir, &tool_in(&dir))
    );
    assert_eq!(
        (
            a.signed().unwrap().publisher.as_str(),
            a.signed().unwrap().key_id.as_str(),
            a.signed().unwrap().source.as_str()
        ),
        ("pluxy", "k1", roots.source.as_str())
    );
    assert_eq!(a.public_key(), hex(roots.key.as_bytes()));
    assert_eq!(a.signed().unwrap().public_key, hex(roots.key.as_bytes()));
    assert_eq!(a.operations[0].id, "inspect");
    assert_eq!(
        c.get("pluxy/tool").unwrap().active.tree["data/blob"],
        digest(&blob())
    );
    assert_eq!(a.program_sha256(), digest(&tool_bytes("1.0.0")));
    #[cfg(native_stack)]
    {
        let action = a.confirmation();
        assert_eq!(action.chain.len(), 1);
        assert_eq!(action.chain[0].id, "main window");
        assert_eq!(action.executor.id, "pluxy/tool");
        assert_eq!(action.executor.digest, sha);
        assert!(action.native_tool);
        assert_eq!(action.files, vec![tool_in(&dir)]);
        let words = a.enable_headline();
        assert_eq!(
            words.title,
            "Turn on the add-on \u{201c}pluxy/tool\u{201d}?"
        );
        assert_eq!(words.facts[1], "from the curated list");
        assert_eq!(
            words.callout.map(|c| c.text).as_deref(),
            Some("Signed by pluxy.")
        );
    }
    let mut changed = a.clone();
    changed.version = "9".into();
    let e = c.admit_checked(&changed, &roots).unwrap_err();
    assert!(e.contains("changed while it was being confirmed"), "{e}");
    assert!(c.admitted("pluxy/tool", &roots).is_err());
    c.admit_checked(&a, &roots).unwrap();
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), a);
    assert!(c.view(&roots).packages[0].authorized);
    let e = c.admitted("pluxy/tool", &NoRoots).unwrap_err();
    assert!(e.contains("not configured"), "{e}");
    {
        let mut unrooted = Catalog::open(d.clone(), false, &NoRoots);
        let v = unrooted.view(&NoRoots).packages.remove(0);
        assert_eq!((v.trust, v.authorized), (Trust::Unverified, false));
        unrooted.packages.get_mut("pluxy/tool").unwrap().enabled = false;
        let u = candidate(&unrooted, "pluxy/tool", &NoRoots).unwrap();
        assert_eq!((u.trust(), u.signed()), (Trust::Unverified, None));
    }
    let mut safe = Catalog::open(d.clone(), true, &roots);
    let e = safe.admitted("pluxy/tool", &roots).unwrap_err();
    assert!(e.contains("safe mode"), "{e}");
    let e = safe.admit_checked(&a, &roots).unwrap_err();
    assert!(e.contains("safe mode"), "{e}");
    assert_eq!(
        Catalog::open(d.clone(), false, &roots)
            .admitted("pluxy/tool", &roots)
            .unwrap(),
        a
    );

    let saved = c.packages["pluxy/tool"].admission.clone().unwrap();
    for change in [
        (|a: &mut Admission| a.host_contract += 1) as fn(&mut Admission),
        |a: &mut Admission| a.public_key = hex(signing_key().verifying_key().as_bytes()),
    ] {
        let mut x = saved.clone();
        change(&mut x);
        c.packages.get_mut("pluxy/tool").unwrap().admission = Some(x);
        let e = c.admitted("pluxy/tool", &roots).unwrap_err();
        assert!(e.contains("signing key or host contract changed"), "{e}");
    }
    c.packages.get_mut("pluxy/tool").unwrap().admission = Some(saved);
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), a);

    c.set_enabled("pluxy/tool", false, &roots).unwrap();
    assert!(c.get("pluxy/tool").unwrap().admission.is_none());
    assert!(c.admitted("pluxy/tool", &roots).is_err());
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    let e = candidate(&c, "pluxy/tool", &roots).unwrap_err();
    assert!(e.contains("enabled already"), "{e}");

    install(&mut c, "1.1.0").unwrap();
    let p = c.get("pluxy/tool").unwrap();
    assert!(!p.enabled && p.admission.is_none(), "{p:?}");
    let b = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&b, &roots).unwrap();
    c.rollback("pluxy/tool").unwrap();
    let p = c.get("pluxy/tool").unwrap();
    assert!(
        !p.enabled && p.admission.is_none() && p.active.sha256 == sha,
        "{p:?}"
    );
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    c.admitted("pluxy/tool", &roots).unwrap();

    let m = std::sync::Mutex::new(c);
    assert_eq!(admitted_unlocked(&m, "pluxy/tool", &roots).unwrap(), a);
    m.lock()
        .unwrap()
        .set_enabled("pluxy/tool", false, &roots)
        .unwrap();
    assert!(admitted_unlocked(&m, "pluxy/tool", &roots)
        .unwrap_err()
        .contains("disabled"));
    let a = native_candidate_unlocked(&m, "pluxy/tool", &roots).unwrap();
    let mut changed = a.clone();
    changed.installed_at += 1;
    let e = m
        .lock()
        .unwrap()
        .admit_checked(&changed, &roots)
        .unwrap_err();
    assert!(e.contains("changed while it was being confirmed"), "{e}");
    m.lock().unwrap().admit_checked(&a, &roots).unwrap();
    assert_eq!(admitted_unlocked(&m, "pluxy/tool", &roots).unwrap(), a);
    let reads = std::cell::Cell::new(0);
    let e = admission::checked_unlocked(&m, |c| {
        reads.set(reads.get() + 1);
        let (mut r, tree) = c.admitted_record("pluxy/tool", &roots)?;
        if reads.get() == 2 {
            r.installed_at += 1;
        }
        Ok((r, tree))
    })
    .unwrap_err();
    assert!(e.contains("changed while its files were checked"), "{e}");
    #[cfg(unix)]
    let c = m.into_inner().unwrap();

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        thaw(&dir);
        let tool = dir.join("bin").join("tool");
        fs::set_permissions(&tool, fs::Permissions::from_mode(0o755)).unwrap();
        fs::write(&tool, "#!/bin/sh\necho changed\n").unwrap();
        let e = c.admitted("pluxy/tool", &roots).unwrap_err();
        assert!(e.contains("changed since they were installed"), "{e}");
        let e = admitted_unlocked(&std::sync::Mutex::new(c), "pluxy/tool", &roots).unwrap_err();
        assert!(e.contains("changed since they were installed"), "{e}");
    }
}

#[test]
fn a_package_whose_publisher_a_root_now_reserves_is_disabled() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    install(&mut c, &package("acme/page", "1"), local("a")).unwrap();
    install(&mut c, &package("example/page", "1"), local("e")).unwrap();
    c.page("acme/page", "p").unwrap();
    let acme = TestRoots {
        publisher: "acme".into(),
        ..native_fixture(&root.join("roots")).1
    };
    let mut c = Catalog::open(d.clone(), false, &acme);
    assert!(!c.get("acme/page").unwrap().enabled);
    let e = c.page("acme/page", "p").unwrap_err();
    assert!(e.contains("disabled"), "{e}");
    let sha = c.get("acme/page").unwrap().active.sha256.clone();
    assert!(c.asset_file("acme/page", &sha, "index.html").is_none());
    let w = c.view(&acme).warning.unwrap_or_default();
    assert!(w.contains("acme/page") && w.contains("reserved"), "{w}");
    let e = c.set_enabled("acme/page", true, &acme).unwrap_err();
    assert!(e.contains("reserved"), "{e}");
    assert!(c.get("example/page").unwrap().enabled);
    c.page("example/page", "p").unwrap();
    c.set_enabled("example/page", false, &acme).unwrap();
    c.set_enabled("example/page", true, &acme).unwrap();
    c.remove("acme/page").unwrap();
}

fn native_with(id: &str, version: &str, extra: Value) -> Vec<u8> {
    let mut m = serde_json::json!({
        "manifest_version": 1, "id": id, "version": version,
        "app": {"version": 0, "tier": "native", "host_versions": [0],
            "programs": {platform(): TOOL},
            "operations": [
                {"id": "read", "description": "Read", "effect": "read",
                    "input_schema": {"type": "object"}, "output_schema": {"type": "object"}},
                {"id": "write", "description": "Write",
                    "input_schema": {"type": "object"}, "output_schema": {"type": "object"}},
                {"id": "hidden", "description": "Not exported", "effect": "read",
                    "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}],
            "state": {"version": 0, "readable_versions": [0]}}
    });
    if let Value::Object(o) = extra {
        for (k, v) in o {
            m["app"][k] = v;
        }
    }
    let m = serde_json::to_vec(&m).unwrap();
    let mut b = tar::Builder::new(Vec::new());
    for (name, data, mode) in [
        ("pluxy-extension.json", m.as_slice(), 0o644),
        (
            TOOL,
            tool_bytes(&format!("{id} {version}")).as_slice(),
            0o755,
        ),
    ] {
        let mut h = tar::Header::new_gnu();
        h.set_path(name).unwrap();
        h.set_size(data.len() as u64);
        h.set_mode(mode);
        h.set_entry_type(tar::EntryType::Regular);
        h.set_cksum();
        b.append(&h, data).unwrap();
    }
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(&b.into_inner().unwrap()).unwrap();
    gz.finish().unwrap()
}

fn import(package: &str, contract: &[i64], ops: &[&str], required: bool) -> Value {
    serde_json::json!({"package": package, "contract": contract, "operations": ops, "required": required})
}

#[test]
fn an_operations_description_is_one_short_paragraph() {
    let check = |description: &str| {
        let m = serde_json::json!({"manifest_version": 1, "id": "pluxy/a", "version": "1",
            "app": {"version": 0, "tier": "native", "host_versions": [0],
                "programs": {platform(): TOOL},
                "operations": [{"id": "op", "description": description,
                    "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}],
                "state": {"version": 0, "readable_versions": [0]}}});
        validate(&serde_json::from_value::<Manifest>(m).unwrap()).map(|_| ())
    };
    assert!(check(&"d".repeat(800)).is_ok());
    for bad in [
        "d".repeat(801),
        "Writes.\nNothing is written.".into(),
        "a\u{2028}b".into(),
    ] {
        let e = check(&bad).unwrap_err();
        assert!(
            e.contains("app.operations op description must be one line of at most 800"),
            "{e}"
        );
    }
    let tools = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../coding-tools");
    let mut seen = 0;
    for entry in fs::read_dir(&tools).unwrap() {
        let file = entry.unwrap().path().join("pluxy-extension.json");
        let Ok(bytes) = fs::read(&file) else { continue };
        let m: Value = serde_json::from_slice(&bytes).unwrap();
        for op in m["app"]["operations"].as_array().into_iter().flatten() {
            let d = op["description"].as_str().unwrap();
            assert!(check(d).is_ok(), "{}: {}", file.display(), op["id"]);
            seen += 1;
        }
    }
    assert!(seen > 20, "read {seen} shipped operations");
}

#[test]
fn imports_exports_and_effects_are_validated() {
    let check = |tier: &str, extra: Value| {
        let mut m = serde_json::json!({"manifest_version": 1, "id": "pluxy/a", "version": "1",
            "app": {"version": 0, "tier": tier, "host_versions": [0]}});
        if tier == "native" {
            m["app"]["programs"] = serde_json::json!({platform(): TOOL});
            m["app"]["operations"] = serde_json::json!([{"id": "op", "description": "d",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}]);
            m["app"]["state"] = serde_json::json!({"version": 0, "readable_versions": [0]});
        }
        if let Value::Object(o) = extra {
            for (k, v) in o {
                m["app"][k] = v;
            }
        }
        let m: Manifest = serde_json::from_value(m).unwrap();
        validate(&m).and_then(|app| imports::import_decls(&m.id, app.as_ref().unwrap()))
    };
    let good = import("pluxy/b", &[1], &["op"], true);
    assert!(check("web", serde_json::json!({"imports": [good]})).is_ok());
    assert!(check(
        "native",
        serde_json::json!({"imports": [good],
        "exports": {"contract": 1, "operations": ["op"]}})
    )
    .is_ok());
    let op = |effect: &str, schema: Value| {
        serde_json::json!({"operations": [{"id": "op", "description": "d", "effect": effect,
            "input_schema": schema, "output_schema": {"type": "object"}}]})
    };
    let launch_schema =
        serde_json::json!({"type": "object", "required": ["executable", "argv", "cwd"]});
    assert!(check("native", op("launch", launch_schema)).is_ok());
    for (tier, bad, says) in [
        (
            "web",
            serde_json::json!({"exports": {"contract": 1, "operations": ["op"]}}),
            "exports",
        ),
        (
            "native",
            serde_json::json!({"exports": {"contract": 1, "operations": ["nope"]}}),
            "app.exports",
        ),
        (
            "native",
            serde_json::json!({"exports": {"operations": ["op"]}}),
            "app.exports",
        ),
        (
            "native",
            serde_json::json!({"exports": {"contract": -1, "operations": ["op"]}}),
            "app.exports",
        ),
        (
            "native",
            serde_json::json!({"exports": {"contract": 1, "operations": ["op", "op"]}}),
            "app.exports",
        ),
        (
            "web",
            serde_json::json!({"imports": [good, good]}),
            "app.imports",
        ),
        (
            "web",
            serde_json::json!({"imports": [import("pluxy/b", &[], &["op"], true)]}),
            "app.imports",
        ),
        (
            "web",
            serde_json::json!({"imports": [import("pluxy/b", &[-1], &["op"], true)]}),
            "app.imports",
        ),
        (
            "web",
            serde_json::json!({"imports": [import("pluxy/b", &[1], &[], true)]}),
            "app.imports",
        ),
        (
            "web",
            serde_json::json!({"imports": [import("pluxy/b", &[1], &["Op"], true)]}),
            "app.imports",
        ),
        (
            "web",
            serde_json::json!({"imports": [import("B", &[1], &["op"], true)]}),
            "app.imports",
        ),
        (
            "web",
            serde_json::json!({"imports": [import("pluxy/a", &[1], &["op"], true)]}),
            "imports itself",
        ),
        (
            "native",
            op("delete", serde_json::json!({"type": "object"})),
            "effect",
        ),
        (
            "native",
            op(
                "launch",
                serde_json::json!({"type": "object", "required": ["argv", "cwd"]}),
            ),
            "launch",
        ),
    ] {
        let e = check(tier, bad.clone()).unwrap_err();
        assert!(e.contains(says), "{bad}: {e}");
    }
    let secret = |secrets: Value, schema: Value| {
        serde_json::json!({"operations": [{"id": "op", "description": "d", "effect": "read",
            "secrets": secrets, "input_schema": schema, "output_schema": {"type": "object"}}]})
    };
    let keyed = serde_json::json!({"type": "object", "properties": {"key": {"type": "string"}}});
    let ok = check(
        "native",
        secret(serde_json::json!({"key": "reference"}), keyed.clone()),
    )
    .unwrap();
    assert!(ok.is_empty());
    assert!(check(
        "native",
        serde_json::json!({"operations": [{"id": "op", "description": "d", "effect": "launch",
            "secrets": {"key": "reference"}, "output_schema": {"type": "object"},
            "input_schema": {"type": "object", "required": ["executable", "argv", "cwd"],
                "properties": {"key": {"type": "string"}}}}]}),
    )
    .is_ok());
    let mut passing = import("pluxy/b", &[1], &["op"], true);
    passing["secrets"] = serde_json::json!(["op"]);
    assert_eq!(
        check("native", serde_json::json!({"imports": [passing]})).unwrap()[0].secrets,
        vec!["op".to_string()]
    );
    let mut stray = import("pluxy/b", &[1], &["op"], true);
    stray["secrets"] = serde_json::json!(["other"]);
    for (tier, bad, says) in [
        (
            "native",
            secret(serde_json::json!({"key": "copy"}), keyed.clone()),
            "value or reference",
        ),
        (
            "native",
            secret(
                serde_json::json!({"key": "value"}),
                serde_json::json!({"type": "object"}),
            ),
            "string property",
        ),
        (
            "native",
            secret(
                serde_json::json!({"key": "value"}),
                serde_json::json!({"type": "object", "properties": {"key": {"type": "integer"}}}),
            ),
            "string property",
        ),
        ("native", serde_json::json!({"imports": [stray]}), "secrets"),
        (
            "native",
            serde_json::json!({"operations": [{"id": "op", "description": "d", "effect": "launch",
                "secrets": {"key": "value"}, "output_schema": {"type": "object"},
                "input_schema": {"type": "object", "required": ["executable", "argv", "cwd"],
                    "properties": {"key": {"type": "string"}}}}]}),
            "a launch's secret field key is a reference",
        ),
        (
            "web",
            serde_json::json!({"imports": [passing]}),
            "cannot pass secrets",
        ),
    ] {
        let e = check(tier, bad.clone()).unwrap_err();
        assert!(e.contains(says), "{bad}: {e}");
    }
    let many: Vec<Value> = (0..17)
        .map(|i| import(&format!("pluxy/t{i}"), &[1], &["op"], true))
        .collect();
    assert!(check("web", serde_json::json!({"imports": many}))
        .unwrap_err()
        .contains("more than 16"));
    assert!(check("native", Value::Null).is_ok());
}

#[test]
fn a_disclose_operation_is_accepted_asks_each_call_and_is_never_remembered() {
    let manifest = serde_json::json!({"manifest_version": 1, "id": "pluxy/reader", "version": "1.0.0",
        "app": {"version": 0, "tier": "native", "host_versions": [0],
            "programs": {"linux/amd64": "bin/r"},
            "operations": [{"id": "detail", "description": "Show a session", "effect": "disclose",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}],
            "state": {"version": 0, "readable_versions": [0]}}});
    let m: Manifest = serde_json::from_value(manifest).unwrap();
    assert!(validate(&m).unwrap().is_some());
    for effect in ["disclose", "write", "launch", "Read", "read ", "", "delete"] {
        assert!(asks_each_call(effect), "{effect:?}");
    }
    assert!(!asks_each_call("read"));
    for effect in ["disclose", "write", "read", "Launch"] {
        assert!(!may_remember(effect), "{effect:?}");
    }
    assert!(may_remember("launch"));
    assert_eq!(effect_label("disclose"), "shows content");
    assert_eq!(effect_label("write"), "write");
}

#[test]
fn produced_and_consumed_kinds_are_validated() {
    let check = |tier: &str, extra: Value| {
        let mut m = serde_json::json!({"manifest_version": 1, "id": "pluxy/a", "version": "1",
            "app": {"version": 0, "tier": tier, "host_versions": [0]}});
        if tier == "native" {
            m["app"]["programs"] = serde_json::json!({platform(): TOOL});
            m["app"]["operations"] = serde_json::json!([{"id": "op", "description": "d",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}]);
            m["app"]["state"] = serde_json::json!({"version": 0, "readable_versions": [0]});
        }
        if let Value::Object(o) = extra {
            for (k, v) in o {
                m["app"][k] = v;
            }
        }
        let m: Manifest = serde_json::from_value(m).unwrap();
        validate(&m).and_then(|app| jobs::decls(&m.id, app.as_ref().unwrap()))
    };
    let produce = serde_json::json!({"kind": "pluxy/hub/items", "schema": 1, "operation": "op"});
    let consume = serde_json::json!({"kind": "pluxy/a/items", "schema": [1], "deliver": "op"});
    let two_ops = |extra: Value| {
        let mut e = serde_json::json!({"operations": [
            {"id": "op", "description": "d",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}},
            {"id": "scan", "description": "d",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}]});
        if let (Some(m), Value::Object(x)) = (e.as_object_mut(), extra) {
            m.extend(x);
        }
        e
    };
    let (p, c) = check(
        "native",
        two_ops(serde_json::json!({"produces": [
            {"kind": "pluxy/hub/items", "schema": 1, "operation": "scan"}],
            "consumes": [consume]})),
    )
    .unwrap();
    assert_eq!((p.len(), c.len(), c[0].deliver.as_str()), (1, 1, "op"));
    let with_secret = |extra: Value| {
        let mut e = two_ops(extra);
        e["operations"].as_array_mut().unwrap().push(serde_json::json!({"id": "keyed",
            "description": "d", "secrets": {"key": "reference"}, "output_schema": {"type": "object"},
            "input_schema": {"type": "object", "properties": {"key": {"type": "string"}}}}));
        e
    };
    assert!(check(
        "native",
        with_secret(serde_json::json!({"produces": [
            {"kind": "pluxy/hub/items", "schema": 1, "operation": "scan"}],
            "consumes": [consume]})),
    )
    .is_ok());
    assert!(check("native", serde_json::json!({"produces": [produce]})).is_ok());
    let effect_ops = |deliver: &str, scan: &str| {
        serde_json::json!({"operations": [
            {"id": "op", "description": "d", "effect": deliver,
                "input_schema": {"type": "object", "required": ["executable", "argv", "cwd"]},
                "output_schema": {"type": "object"}},
            {"id": "scan", "description": "d", "effect": scan,
                "input_schema": {"type": "object", "required": ["executable", "argv", "cwd"]},
                "output_schema": {"type": "object"}}],
            "produces": [{"kind": "pluxy/hub/items", "schema": 1, "operation": "scan"}],
            "consumes": [consume]})
    };
    for ok in ["read", "write"] {
        assert!(check("native", effect_ops(ok, "disclose")).is_ok(), "{ok}");
    }
    assert!(check("native", effect_ops("read", "launch")).is_ok());
    for bad in ["disclose", "launch"] {
        let e = check("native", effect_ops(bad, "read")).unwrap_err();
        assert!(e.contains("deliveries are the host's calls"), "{bad}: {e}");
    }
    for (tier, bad, says) in [
        ("web", serde_json::json!({"produces": [produce]}), "jobs"),
        ("web", serde_json::json!({"consumes": [consume]}), "jobs"),
        (
            "native",
            serde_json::json!({"produces": [produce, produce]}),
            "more than once",
        ),
        (
            "native",
            serde_json::json!({"consumes": [consume, consume]}),
            "more than once",
        ),
        (
            "native",
            serde_json::json!({"consumes": [{"kind": "pluxy/hub/items", "schema": [1], "deliver": "op"}]}),
            "its own namespace",
        ),
        (
            "native",
            serde_json::json!({"consumes": [consume],
                "exports": {"contract": 1, "operations": ["op"]}}),
            "cannot be exported",
        ),
        (
            "native",
            serde_json::json!({"produces": [produce], "consumes": [consume]}),
            "also a deliver operation",
        ),
        (
            "native",
            serde_json::json!({"produces": [{"kind": "items", "schema": 1, "operation": "op"}]}),
            "app.produces",
        ),
        (
            "native",
            serde_json::json!({"produces": [{"kind": "pluxy/hub/items", "operation": "op"}]}),
            "app.produces",
        ),
        (
            "native",
            serde_json::json!({"produces": [{"kind": "pluxy/hub/items", "schema": 1, "operation": "nope"}]}),
            "app.produces",
        ),
        (
            "native",
            serde_json::json!({"consumes": [{"kind": "pluxy/a/items", "schema": [], "deliver": "op"}]}),
            "app.consumes",
        ),
        (
            "native",
            serde_json::json!({"consumes": [{"kind": "pluxy/a/items", "schema": [1], "deliver": "nope"}]}),
            "app.consumes",
        ),
        (
            "native",
            with_secret(serde_json::json!({"produces": [
                {"kind": "pluxy/hub/items", "schema": 1, "operation": "keyed"}]})),
            "takes no secrets",
        ),
        (
            "native",
            with_secret(serde_json::json!({"consumes": [
                {"kind": "pluxy/a/items", "schema": [1], "deliver": "keyed"}]})),
            "takes no secrets",
        ),
    ] {
        let e = check(tier, bad.clone()).unwrap_err();
        assert!(e.contains(says), "{bad}: {e}");
    }
}

fn routing_catalog(root: &Path) -> (Catalog, TestRoots) {
    let d = dirs(root);
    let reg = root.join("reg");
    fs::create_dir_all(&reg).unwrap();
    let mut rnd = [0u8; 32];
    getrandom::fill(&mut rnd).unwrap();
    let key = ed25519_dalek::SigningKey::from_bytes(&rnd);
    let exports = serde_json::json!({"exports": {"contract": 1, "operations": ["read", "write"]}});
    let tools: Vec<(&str, &str, Value)> = vec![
        ("pluxy/target", "1.0.0", exports.clone()),
        ("pluxy/target", "2.0.0", exports),
        (
            "pluxy/relay",
            "1.0.0",
            serde_json::json!({"imports": [import("pluxy/target", &[1], &["read"], true)]}),
        ),
        (
            "pluxy/needs2",
            "1.0.0",
            serde_json::json!({"imports": [import("pluxy/target", &[2], &["read"], true)]}),
        ),
        (
            "pluxy/hidden",
            "1.0.0",
            serde_json::json!({"imports": [import("pluxy/target", &[1], &["hidden"], true)]}),
        ),
        (
            "pluxy/opt",
            "1.0.0",
            serde_json::json!({"imports": [import("pluxy/missing", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/ca",
            "1.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
            "imports": [import("pluxy/cb", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/cb",
            "1.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
            "imports": [import("pluxy/cc", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/cc",
            "1.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
            "imports": [import("pluxy/ca", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/sa",
            "1.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]}}),
        ),
        (
            "pluxy/sa",
            "2.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
            "imports": [import("pluxy/sb", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/sb",
            "1.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
            "imports": [import("pluxy/sa", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/sd",
            "1.0.0",
            serde_json::json!({"imports": [import("pluxy/target", &[1], &["read"], true)]}),
        ),
        ("pluxy/sd", "2.0.0", serde_json::json!({})),
        ("pluxy/se", "1.0.0", serde_json::json!({})),
        (
            "pluxy/jhub",
            "1.0.0",
            serde_json::json!({"consumes": [{"kind": "pluxy/jhub/items", "schema": [1],
                "deliver": "hidden"}]}),
        ),
        (
            "pluxy/jsrc",
            "1.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
                "produces": [{"kind": "pluxy/jhub/items", "schema": 1, "operation": "read"},
                    {"kind": "pluxy/jimp/items", "schema": 1, "operation": "read"}]}),
        ),
        (
            "pluxy/jsrc",
            "2.0.0",
            serde_json::json!({"exports": {"contract": 1, "operations": ["read"]},
                "produces": [{"kind": "pluxy/jhub/items", "schema": 1, "operation": "read"}]}),
        ),
        (
            "pluxy/jsrc2",
            "1.0.0",
            serde_json::json!({"produces": [{"kind": "pluxy/jhub/items", "schema": 2,
                "operation": "read"}]}),
        ),
        (
            "pluxy/jimp",
            "1.0.0",
            serde_json::json!({"consumes": [{"kind": "pluxy/jimp/items", "schema": [1],
                "deliver": "hidden"}],
                "imports": [import("pluxy/jsrc", &[1], &["read"], false)]}),
        ),
        (
            "pluxy/se",
            "2.0.0",
            serde_json::json!({"imports": [import("pluxy/target", &[1], &["read"], true)]}),
        ),
    ];
    let mut packages = serde_json::Map::new();
    let mut add = |id: &str, version: &str, bytes: Vec<u8>, tier: &str| {
        let file = format!("{}-{version}.tar.gz", id.replace('/', "-"));
        fs::write(reg.join(&file), &bytes).unwrap();
        let a = signed_artifact_as(&file, &bytes, Some((&key, id, version)), tier);
        let e = packages
            .entry(id.to_string())
            .or_insert_with(|| serde_json::json!({"releases": []}));
        e["releases"]
            .as_array_mut()
            .unwrap()
            .push(serde_json::json!({"version": version, "artifacts": {platform(): a}}));
    };
    for (id, version, extra) in &tools {
        add(
            id,
            version,
            native_with(id, version, extra.clone()),
            "native",
        );
    }
    let web = |id: &str, imports: Value| {
        let m = manifest(id, "1.0.0", serde_json::json!({"imports": imports}));
        archive(&[
            ("pluxy-extension.json", &m),
            ("pages/index.html", b"<p>guide"),
        ])
    };
    for id in ["pluxy/guide", "pluxy/manual"] {
        add(
            id,
            "1.0.0",
            web(
                id,
                serde_json::json!([import("pluxy/target", &[1], &["read", "write"], true)]),
            ),
            "web",
        );
    }
    let index = serde_json::json!({"registry_version": 0, "packages": packages});
    fs::write(
        reg.join("curated.json"),
        serde_json::to_vec(&index).unwrap(),
    )
    .unwrap();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "curated", "url": reg.join("curated.json")}]}))
        .unwrap(),
    )
    .unwrap();
    let roots = TestRoots {
        publisher: "pluxy".into(),
        source: reg.join("curated.json").display().to_string(),
        key_id: "k1".into(),
        key: key.verifying_key(),
    };
    let mut c = Catalog::open(d.clone(), false, &roots);
    for id in [
        "pluxy/target",
        "pluxy/relay",
        "pluxy/needs2",
        "pluxy/hidden",
        "pluxy/opt",
        "pluxy/ca",
        "pluxy/cb",
        "pluxy/cc",
        "pluxy/sa",
        "pluxy/sb",
        "pluxy/sd",
        "pluxy/se",
        "pluxy/jhub",
        "pluxy/jsrc",
        "pluxy/jsrc2",
        "pluxy/jimp",
        "pluxy/guide",
        "pluxy/manual",
    ] {
        c.commit(stage_from_registry(&d, &roots, "curated", id, Some("1.0.0")).unwrap())
            .unwrap();
    }
    let viewer = manifest(
        "example/viewer",
        "1.0.0",
        serde_json::json!({"imports": [import("pluxy/target", &[1], &["read"], true)]}),
    );
    install(
        &mut c,
        &archive(&[
            ("pluxy-extension.json", &viewer),
            ("pages/index.html", b"<p>v"),
        ]),
        local("viewer.tar.gz"),
    )
    .unwrap();
    (c, roots)
}

#[test]
fn a_swap_checks_dependencies_and_cycles_when_staged_and_when_committed() {
    let root = temp();
    let (mut c, roots) = routing_catalog(&root);
    let d = dirs(&root);
    let stage =
        |id: &str, v: &str| stage_from_registry(&d, &roots, "curated", id, Some(v)).unwrap();
    enable(&mut c, "pluxy/sa", &roots).unwrap();
    enable(&mut c, "pluxy/sb", &roots).unwrap();
    let e = c
        .swap_update(stage("pluxy/sa", "2.0.0"), &roots)
        .unwrap_err();
    assert!(e.contains("cycle") && e.contains("pluxy/sb"), "{e}");
    assert_eq!(c.get("pluxy/sa").unwrap().active.version, "1.0.0");
    c.set_enabled("pluxy/sb", false, &roots).unwrap();
    let s = c.swap_update(stage("pluxy/sa", "2.0.0"), &roots).unwrap();
    c.commit_swap(s, &roots).unwrap();
    assert_eq!(c.get("pluxy/sa").unwrap().active.version, "2.0.0");

    enable(&mut c, "pluxy/target", &roots).unwrap();
    enable(&mut c, "pluxy/sd", &roots).unwrap();
    let s = c.swap_update(stage("pluxy/sd", "2.0.0"), &roots).unwrap();
    c.commit_swap(s, &roots).unwrap();
    c.set_enabled("pluxy/target", false, &roots).unwrap();
    let e = c.swap_rollback("pluxy/sd", &roots).unwrap_err();
    assert!(e.contains("requires pluxy/target"), "{e}");
    enable(&mut c, "pluxy/target", &roots).unwrap();
    let s = c.swap_rollback("pluxy/sd", &roots).unwrap();
    c.commit_swap(s, &roots).unwrap();
    assert_eq!(c.get("pluxy/sd").unwrap().active.version, "1.0.0");

    enable(&mut c, "pluxy/se", &roots).unwrap();
    let s = c.swap_update(stage("pluxy/se", "2.0.0"), &roots).unwrap();
    c.swap_current(&s, &roots).unwrap();
    c.set_enabled("pluxy/target", false, &roots).unwrap();
    assert!(c.swap_current(&s, &roots).is_err());
    let e = c.commit_swap(s, &roots).unwrap_err();
    assert!(e.contains("requires pluxy/target"), "{e}");
    assert_eq!(c.get("pluxy/se").unwrap().active.version, "1.0.0");
    enable(&mut c, "pluxy/target", &roots).unwrap();
    let s = c.swap_update(stage("pluxy/se", "2.0.0"), &roots).unwrap();
    c.commit_swap(s, &roots).unwrap();
    assert_eq!(c.get("pluxy/se").unwrap().active.version, "2.0.0");
}

fn enable(c: &mut Catalog, id: &str, roots: &TestRoots) -> Result<(), String> {
    let a = candidate(c, id, roots)?;
    c.admit_checked(&a, roots)
}

#[test]
fn failed_catalog_changes_keep_import_choices_through_the_next_save() {
    let root = temp();
    let (mut c, roots) = routing_catalog(&root);
    let d = dirs(&root);
    let target = "pluxy/target";
    let stage = |v| stage_from_registry(&d, &roots, "curated", target, Some(v)).unwrap();
    c.commit(stage("2.0.0")).unwrap();
    enable(&mut c, target, &roots).unwrap();
    let before = c.get(target).unwrap().clone();
    let choices = ["pluxy/guide", "pluxy/manual"].map(|id| {
        let consent = c.consent_candidate(id, &roots).unwrap();
        c.allow_imports(id, &consent, &roots).unwrap();
        (id, c.get(id).unwrap().consent.clone().unwrap())
    });
    let check = |catalog: &Catalog| {
        assert_eq!(catalog.get(target), Some(&before));
        for (id, choice) in &choices {
            assert_eq!(catalog.get(id).unwrap().consent.as_ref(), Some(choice));
            let page = (*id, choice.sha256.as_str());
            assert!(catalog.page_grant(page, target, "read", &roots).is_ok());
            assert!(catalog.page_grant(page, target, "hidden", &roots).is_err());
        }
    };
    check(&c);
    let mut fail_save = |change: &dyn Fn(&mut Catalog) -> Result<(), String>| {
        let saved = root.join("saved.json");
        fs::rename(d.catalog(), &saved).unwrap();
        fs::create_dir(d.catalog()).unwrap();
        let error = change(&mut c).unwrap_err();
        assert!(error.contains("catalog.json"), "{error}");
        fs::remove_dir(d.catalog()).unwrap();
        fs::rename(&saved, d.catalog()).unwrap();
        check(&c);
        let enabled = !c.get("example/viewer").unwrap().enabled;
        c.set_enabled("example/viewer", enabled, &roots).unwrap();
        let reopened = Catalog::open(d.clone(), false, &roots);
        assert_eq!(reopened.get("example/viewer").unwrap().enabled, enabled);
        check(&reopened);
    };
    fail_save(&|c| c.set_enabled(target, false, &roots));
    fail_save(&|c| c.remove(target));
    fail_save(&|c| c.commit(stage("1.0.0")));
    fail_save(&|c| c.rollback(target));
    fail_save(&|c| {
        let swap = c.swap_update(stage("1.0.0"), &roots).unwrap();
        c.commit_swap(swap, &roots)
    });
    fail_save(&|c| {
        let swap = c.swap_rollback(target, &roots).unwrap();
        c.commit_swap(swap, &roots)
    });

    c.set_enabled(target, false, &roots).unwrap();
    let reopened = Catalog::open(d, false, &roots);
    for (id, _) in choices {
        assert!(c.get(id).unwrap().consent.is_none());
        assert!(reopened.get(id).unwrap().consent.is_none());
    }
}

#[test]
fn dependencies_cycles_consent_and_grants() {
    let root = temp();
    let (mut c, roots) = routing_catalog(&root);
    let e = enable(&mut c, "pluxy/relay", &roots).unwrap_err();
    assert!(
        e.contains("requires pluxy/target") && e.contains("disabled"),
        "{e}"
    );
    enable(&mut c, "pluxy/target", &roots).unwrap();
    let e = enable(&mut c, "pluxy/needs2", &roots).unwrap_err();
    assert!(e.contains("exports contract 1"), "{e}");
    let e = enable(&mut c, "pluxy/hidden", &roots).unwrap_err();
    assert!(e.contains("does not export hidden"), "{e}");
    enable(&mut c, "pluxy/opt", &roots).unwrap();
    let a = candidate(&c, "pluxy/relay", &roots).unwrap();
    #[cfg(native_stack)]
    {
        let what = a.confirmation().what;
        assert!(
            what.contains("Imports: pluxy/target (export contract [1], required): read"),
            "{what}"
        );
    }
    c.admit_checked(&a, &roots).unwrap();
    enable(&mut c, "pluxy/ca", &roots).unwrap();
    enable(&mut c, "pluxy/cb", &roots).unwrap();
    let e = enable(&mut c, "pluxy/cc", &roots).unwrap_err();
    assert!(e.contains("cycle") && e.contains("pluxy/ca"), "{e}");
    assert_eq!(
        c.main_grant("pluxy/target", "hidden", &roots)
            .unwrap()
            .op
            .id,
        "hidden"
    );
    assert_eq!(
        c.main_grant("pluxy/target", "write", &roots)
            .unwrap()
            .op
            .effect,
        "write"
    );
    assert!(c.main_grant("pluxy/target", "nope", &roots).is_err());
    let relay = c.admitted("pluxy/relay", &roots).unwrap();
    let me = ("pluxy/relay", relay.sha256(), relay.installed_at());
    let (g, caller) = c.native_grant(me, "pluxy/target", "read", &roots).unwrap();
    assert_eq!(
        (g.target.id(), g.op.effect.as_str(), caller.id()),
        ("pluxy/target", "read", "pluxy/relay")
    );
    for (target, op) in [
        ("pluxy/target", "write"),
        ("pluxy/target", "hidden"),
        ("pluxy/ca", "read"),
    ] {
        let e = c.native_grant(me, target, op, &roots).unwrap_err();
        assert_eq!(e.code, "permission", "{target} {op}: {e:?}");
    }
    let stale = ("pluxy/relay", relay.sha256(), relay.installed_at() + 1);
    let e = c
        .native_grant(stale, "pluxy/target", "read", &roots)
        .unwrap_err();
    assert!(e.message.contains("changed since this run"), "{e:?}");
    let guide = c.get("pluxy/guide").unwrap().active.sha256.clone();
    let e = c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .unwrap_err();
    assert!(e.message.contains("not allowed"), "{e:?}");
    let viewer = c.get("example/viewer").unwrap().active.sha256.clone();
    let e = c.consent_candidate("example/viewer", &roots).unwrap_err();
    assert!(e.contains("Unverified"), "{e}");
    let e = c
        .page_grant(("example/viewer", &viewer), "pluxy/target", "read", &roots)
        .unwrap_err();
    assert!(e.message.contains("Unverified"), "{e:?}");
    let consent = c.consent_candidate("pluxy/guide", &roots).unwrap();
    assert_eq!(consent.targets.len(), 1);
    #[cfg(native_stack)]
    {
        let what = c
            .consent_confirmation("pluxy/guide", &consent, &roots)
            .unwrap()
            .what;
        assert!(
            what.contains("pluxy/target 1.0.0 read: Read (read)")
                && what.contains("write: Write (write)"),
            "{what}"
        );
    }
    assert!(!c.imports_allowed("pluxy/guide", &roots));
    c.allow_imports("pluxy/guide", &consent, &roots).unwrap();
    assert!(c.imports_allowed("pluxy/guide", &roots));
    let g = c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "write", &roots)
        .unwrap();
    assert_eq!(g.op.effect, "write");
    for (sha, target, op) in [
        (guide.as_str(), "pluxy/target", "hidden"),
        ("0".repeat(64).as_str(), "pluxy/target", "read"),
    ] {
        assert!(
            c.page_grant(("pluxy/guide", sha), target, op, &roots)
                .is_err(),
            "{target} {op}"
        );
    }
    let reopened = Catalog::open(c.dirs.clone(), false, &roots);
    assert!(reopened.imports_allowed("pluxy/guide", &roots));
    c.commit(
        stage_from_registry(
            &c.dirs.clone(),
            &roots,
            "curated",
            "pluxy/target",
            Some("2.0.0"),
        )
        .unwrap(),
    )
    .unwrap();
    enable(&mut c, "pluxy/target", &roots).unwrap();
    let e = c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .unwrap_err();
    assert!(e.message.contains("not allowed"), "{e:?}");
    assert!(c.native_grant(me, "pluxy/target", "read", &roots).is_ok());
    let consent = c.consent_candidate("pluxy/guide", &roots).unwrap();
    c.allow_imports("pluxy/guide", &consent, &roots).unwrap();
    assert!(c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .is_ok());
    let mut old = consent.clone();
    old.targets[0].installed_at += 1;
    assert!(c
        .allow_imports("pluxy/guide", &old, &roots)
        .unwrap_err()
        .contains("changed"));
    c.packages
        .get_mut("pluxy/guide")
        .unwrap()
        .active
        .installed_at += 1;
    assert!(!c.imports_allowed("pluxy/guide", &roots));
    assert!(c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .is_err());
    c.packages
        .get_mut("pluxy/guide")
        .unwrap()
        .active
        .installed_at -= 1;
    assert!(c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .is_ok());
    c.revoke_imports("pluxy/guide").unwrap();
    assert!(c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .is_err());
    c.allow_imports("pluxy/guide", &consent, &roots).unwrap();
    assert!(c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .is_ok());
    c.set_enabled("pluxy/target", false, &roots).unwrap();
    enable(&mut c, "pluxy/target", &roots).unwrap();
    assert!(!c.imports_allowed("pluxy/guide", &roots));
    assert!(c
        .page_grant(("pluxy/guide", &guide), "pluxy/target", "read", &roots)
        .is_err());
    let consent = c.consent_candidate("pluxy/guide", &roots).unwrap();
    c.allow_imports("pluxy/guide", &consent, &roots).unwrap();
    c.set_enabled("pluxy/guide", false, &roots).unwrap();
    c.set_enabled("pluxy/guide", true, &roots).unwrap();
    assert!(!c.imports_allowed("pluxy/guide", &roots));
}

#[test]
fn registrations_and_job_grants_are_the_catalogs() {
    let root = temp();
    let (mut c, roots) = routing_catalog(&root);
    for id in ["pluxy/jhub", "pluxy/jsrc", "pluxy/jsrc2", "pluxy/jimp"] {
        enable(&mut c, id, &roots).unwrap();
    }
    const KIND: &str = "pluxy/jhub/items";
    let hub = c.admitted("pluxy/jhub", &roots).unwrap();
    let me = ("pluxy/jhub", hub.sha256(), hub.installed_at());
    let src = c.admitted("pluxy/jsrc", &roots).unwrap();
    let named = ("pluxy/jsrc", src.sha256(), src.installed_at());
    #[cfg(native_stack)]
    {
        let what = src.confirmation().what;
        assert!(
            what.contains("Produces: pluxy/jhub/items (schema 1, by read)"),
            "{what}"
        );
    }
    let regs = c.registrations(me, KIND, &roots).unwrap();
    assert_eq!(regs.len(), 1, "{regs:?}");
    let r = &regs[0];
    assert_eq!(
        (
            r.package.as_str(),
            r.sha256.as_str(),
            r.generation,
            r.schema
        ),
        ("pluxy/jsrc", src.sha256(), src.installed_at(), 1)
    );
    assert_eq!(r.source, roots.source);
    assert_eq!(
        c.registrations(me, "pluxy/jimp/items", &roots)
            .unwrap_err()
            .code,
        "permission"
    );
    let stale = ("pluxy/jhub", hub.sha256(), hub.installed_at() + 1);
    assert_eq!(
        c.registrations(stale, KIND, &roots).unwrap_err().code,
        "permission"
    );
    let g = c.job_grant(me, KIND, named, &roots).unwrap();
    assert_eq!(
        (g.producer.op.id.as_str(), g.deliver.id.as_str()),
        ("read", "hidden")
    );
    let wrong = ("pluxy/jsrc", hub.sha256(), src.installed_at());
    let e = c.job_grant(me, KIND, wrong, &roots).unwrap_err();
    assert!(e.message.contains("not the release"), "{e:?}");
    let s2 = c.admitted("pluxy/jsrc2", &roots).unwrap();
    let e = c
        .job_grant(
            me,
            KIND,
            ("pluxy/jsrc2", s2.sha256(), s2.installed_at()),
            &roots,
        )
        .unwrap_err();
    assert!(e.message.contains("schema 2"), "{e:?}");
    let imp = c.admitted("pluxy/jimp", &roots).unwrap();
    let e = c
        .job_grant(
            ("pluxy/jimp", imp.sha256(), imp.installed_at()),
            "pluxy/jimp/items",
            named,
            &roots,
        )
        .unwrap_err();
    assert!(e.message.contains("imports pluxy/jsrc"), "{e:?}");
    assert!(c.main_grant("pluxy/jhub", "read", &roots).is_ok());
    let e = c.main_grant("pluxy/jhub", "hidden", &roots).unwrap_err();
    assert!(e.message.contains("host's job deliveries"), "{e:?}");
    c.set_enabled("pluxy/jsrc", false, &roots).unwrap();
    assert!(c.registrations(me, KIND, &roots).unwrap().is_empty());
    assert!(c.job_grant(me, KIND, named, &roots).is_err());
}

#[test]
fn an_enabled_native_tool_is_swapped_only_once_the_swap_commits() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let mut c = Catalog::open(d.clone(), false, &roots);
    let stage =
        |v: &str| stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some(v)).unwrap();
    c.commit(stage("1.0.0")).unwrap();
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    assert!(!c.swaps("pluxy/tool", &stage("1.1.0").release, &roots));
    c.admit_checked(&a, &roots).unwrap();
    let v1 = c.admitted("pluxy/tool", &roots).unwrap();

    let u = stage("1.1.0");
    assert!(c.swaps("pluxy/tool", &u.release, &roots));
    let sha2 = u.release.sha256.clone();
    let s = c.swap_update(u, &roots).unwrap();
    assert_eq!(
        (s.admitted().version(), s.from_version()),
        ("1.1.0", "1.0.0")
    );
    assert_eq!(s.admitted().dir(), d.store().join(&sha2));
    s.verify().unwrap();
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), v1);
    install(&mut c, &package("acme/page", "1"), local("a")).unwrap();
    assert!(store_names(&d).contains(&sha2));
    c.end_swap(s);
    assert!(!store_names(&d).contains(&sha2));
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), v1);
    assert_eq!(c.get("pluxy/tool").unwrap().last_good, None);

    let s = c.swap_update(stage("1.1.0"), &roots).unwrap();
    let v2 = s.admitted().clone();
    c.commit_swap(s, &roots).unwrap();
    let p = c.get("pluxy/tool").unwrap();
    assert!(p.enabled && p.authorized(), "{p:?}");
    assert_eq!(p.last_good.as_ref().unwrap().version, "1.0.0");
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), v2);
    assert_eq!(
        Catalog::open(d.clone(), false, &roots)
            .admitted("pluxy/tool", &roots)
            .unwrap(),
        v2
    );

    let r = c.swap_rollback("pluxy/tool", &roots).unwrap();
    assert_eq!(
        (r.admitted().version(), r.from_version()),
        ("1.0.0", "1.1.0")
    );
    c.set_enabled("pluxy/tool", false, &roots).unwrap();
    let e = c.commit_swap(r, &roots).unwrap_err();
    assert!(e.contains("not an enabled native tool"), "{e}");
    assert_eq!(c.get("pluxy/tool").unwrap().active.version, "1.1.0");
    let b = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&b, &roots).unwrap();
    let stale = c.swap_rollback("pluxy/tool", &roots).unwrap();
    let r = c.swap_rollback("pluxy/tool", &roots).unwrap();
    c.commit_swap(r, &roots).unwrap();
    let e = c.commit_swap(stale, &roots).unwrap_err();
    assert!(e.contains("changed during the swap"), "{e}");
    let p = c.get("pluxy/tool").unwrap();
    assert_eq!(
        (
            p.active.version.as_str(),
            p.last_good.as_ref().unwrap().version.as_str()
        ),
        ("1.0.0", "1.1.0")
    );
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), v1);
    let e = c.swap_update(stage("1.0.0"), &roots).unwrap_err();
    assert!(e.contains("already installed"), "{e}");
}

#[test]
fn a_release_that_cannot_read_the_state_is_refused() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let mut c = Catalog::open(d.clone(), false, &roots);
    let stage =
        |v: &str| stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some(v)).unwrap();
    c.commit(stage("2.0.0")).unwrap();
    let before = store_names(&d);
    let e = c.commit(stage("1.0.0")).unwrap_err();
    assert!(
        e.contains("1.0.0 cannot read the state") && e.contains("version 1"),
        "{e}"
    );
    assert_eq!(store_names(&d), before);
    c.remove("pluxy/tool").unwrap();
    c.commit(stage("1.0.0")).unwrap();
    c.commit(stage("2.0.0")).unwrap();
    let e = c.rollback("pluxy/tool").unwrap_err();
    assert!(e.contains("cannot read the state"), "{e}");
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    let e = c.swap_rollback("pluxy/tool", &roots).unwrap_err();
    assert!(e.contains("cannot read the state"), "{e}");
    let e = c.swap_update(stage("1.0.0"), &roots).unwrap_err();
    assert!(e.contains("cannot read the state"), "{e}");
    assert_eq!(c.admitted("pluxy/tool", &roots).unwrap(), a);
    assert_eq!(c.get("pluxy/tool").unwrap().active.version, "2.0.0");
}

#[test]
fn a_swap_is_checked_again_after_its_confirmation_and_one_update_at_a_time_is_held() {
    let root = temp();
    let (d, roots) = native_fixture(&root);
    let mut c = Catalog::open(d.clone(), false, &roots);
    let stage =
        |v: &str| stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some(v)).unwrap();
    c.commit(stage("1.0.0")).unwrap();
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();

    let s = c.swap_update(stage("1.1.0"), &roots).unwrap();
    let dir = s.admitted().dir().to_path_buf();
    let e = c.swap_update(stage("1.1.0"), &roots).unwrap_err();
    assert!(e.contains("under way"), "{e}");
    assert!(dir.exists());
    c.swap_current(&s, &roots).unwrap();
    c.set_enabled("pluxy/tool", false, &roots).unwrap();
    let e = c.swap_current(&s, &roots).unwrap_err();
    assert!(e.contains("not an enabled native tool"), "{e}");
    c.end_swap(s);
    assert!(!dir.exists());
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    let r = c.swap_update(stage("1.1.0"), &roots).unwrap();
    c.remove("pluxy/tool").unwrap();
    assert!(c.swap_current(&r, &roots).is_err());
    c.end_swap(r);
}

#[cfg(windows)]
#[test]
fn private_folders_are_private_on_windows() {
    use crate::private_windows::tests::{junction, private, temp};
    let t = temp();
    let dir = t.0.join("a").join("b");
    private_dir(&dir).unwrap();
    assert!(private(&dir));
    assert!(private(&t.0.join("a")));
    assert!(!private(&t.0));
    crate::private_windows::tests::readable_by_everyone(&dir);
    assert!(!private(&dir));
    private_dir(&dir).unwrap();
    assert!(private(&dir));
    let target = t.0.join("target");
    fs::create_dir(&target).unwrap();
    let link = t.0.join("link");
    junction(&target, &link);
    assert!(private_dir(&link).is_err());
    assert!(!private(&target));
}

#[cfg(windows)]
#[test]
fn installed_releases_are_read_only_on_windows() {
    let root = temp();
    let d = dirs(&root);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    let release = d.store().join(digest(&v1));
    let file = release.join("pages").join("index.html");
    let denied = |what: &str, r: std::io::Result<()>| {
        assert_eq!(
            r.map_err(|e| e.kind()),
            Err(std::io::ErrorKind::PermissionDenied),
            "{what}"
        )
    };
    as_unprivileged(|| {
        denied("writing a file", fs::write(&file, b"tampered").map(|_| ()));
        denied("deleting a file", fs::remove_file(&file));
        denied(
            "adding a file",
            fs::write(release.join("pages").join("new.html"), b"x"),
        );
        denied("adding a folder", fs::create_dir(release.join("new")));
    });
    assert_eq!(fs::read(&file).unwrap(), b"<p>1.0.0");
    c.remove("example/notes").unwrap();
    assert!(c.take_cleanup().is_none());
    assert!(store_names(&d).is_empty(), "{:?}", store_names(&d));
}

#[cfg(windows)]
fn as_unprivileged(f: impl FnOnce()) {
    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE, LUID};
    use windows_sys::Win32::Security::{
        AdjustTokenPrivileges, ImpersonateSelf, LookupPrivilegeValueW, RevertToSelf,
        SecurityImpersonation, LUID_AND_ATTRIBUTES, SE_PRIVILEGE_REMOVED, TOKEN_ADJUST_PRIVILEGES,
        TOKEN_PRIVILEGES, TOKEN_QUERY,
    };
    use windows_sys::Win32::System::Threading::{GetCurrentThread, OpenThreadToken};
    unsafe {
        assert_ne!(ImpersonateSelf(SecurityImpersonation), 0);
        let mut token: HANDLE = std::ptr::null_mut();
        assert_ne!(
            OpenThreadToken(
                GetCurrentThread(),
                TOKEN_ADJUST_PRIVILEGES | TOKEN_QUERY,
                0,
                &mut token
            ),
            0
        );
        for name in [
            "SeBackupPrivilege",
            "SeRestorePrivilege",
            "SeTakeOwnershipPrivilege",
        ] {
            let wide: Vec<u16> = name.encode_utf16().chain([0]).collect();
            let mut luid = LUID {
                LowPart: 0,
                HighPart: 0,
            };
            if LookupPrivilegeValueW(std::ptr::null(), wide.as_ptr(), &mut luid) == 0 {
                continue;
            }
            let without = TOKEN_PRIVILEGES {
                PrivilegeCount: 1,
                Privileges: [LUID_AND_ATTRIBUTES {
                    Luid: luid,
                    Attributes: SE_PRIVILEGE_REMOVED,
                }],
            };
            AdjustTokenPrivileges(
                token,
                0,
                &without,
                0,
                std::ptr::null_mut(),
                std::ptr::null_mut(),
            );
        }
        CloseHandle(token);
    }
    f();
    assert_ne!(unsafe { RevertToSelf() }, 0);
}

#[cfg(windows)]
#[test]
fn junctions_and_scripts_are_refused_on_windows() {
    use crate::private_windows::tests::junction;
    let root = temp();
    let d = dirs(&root);
    let reg = root.join("reg");
    fs::create_dir_all(reg.join("pkgs")).unwrap();
    let outside = root.join("outside");
    fs::create_dir_all(&outside).unwrap();
    let v1 = package("example/notes", "1.0.0");
    fs::write(outside.join("n1.tar.gz"), &v1).unwrap();
    fs::write(reg.join("pkgs").join("n1.tar.gz"), &v1).unwrap();
    junction(&outside, &reg.join("sub"));
    let p = platform();
    let art = |url: &str| serde_json::json!({p.clone(): {"url": url, "sha256": digest(&v1), "size": v1.len()}});
    let index = serde_json::json!({"registry_version": 0, "packages": {
        "example/notes": {"releases": [
            {"version": "2.0.0", "artifacts": art("sub/n1.tar.gz")},
            {"version": "1.0.0", "artifacts": art("pkgs/n1.tar.gz")}
        ]}
    }});
    fs::write(reg.join("index.json"), serde_json::to_vec(&index).unwrap()).unwrap();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "fixture", "url": reg.join("index.json")}]}))
        .unwrap(),
    )
    .unwrap();
    let e =
        stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("2.0.0")).unwrap_err();
    assert!(e.contains("not a file inside the index's folder"), "{e}");
    stage_from_registry(&d, &NoRoots, "fixture", "example/notes", Some("1.0.0")).unwrap();

    let root = temp();
    let (d, roots) = native_fixture(&root);
    let e = stage_from_registry(&d, &roots, "curated", "pluxy/script", Some("1.0.0")).unwrap_err();
    assert!(e.contains("is not a program (.exe)"), "{e}");
    stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some("1.0.0")).unwrap();
}

const LINUX_TOOL: &str = "bin/tool-linux";

fn wsl_platform() -> &'static str {
    if platform() == "linux/arm64" {
        "linux/amd64"
    } else {
        "linux/arm64"
    }
}

fn native_archive_with(
    id: &str,
    version: &str,
    app: Value,
    files: &[(&str, &[u8], u32)],
) -> Vec<u8> {
    let mut m = serde_json::json!({
        "manifest_version": 1, "id": id, "version": version,
        "app": {"version": 0, "tier": "native", "host_versions": [0],
            "programs": {platform(): TOOL, wsl_platform(): LINUX_TOOL},
            "environments": ["wsl"],
            "operations": [{"id": "inspect", "description": "Report its state",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}],
            "state": {"version": 0, "readable_versions": [0]}}
    });
    if let Value::Object(o) = app {
        for (k, v) in o {
            if v.is_null() {
                m["app"].as_object_mut().unwrap().remove(&k);
            } else {
                m["app"][k] = v;
            }
        }
    }
    let m = serde_json::to_vec(&m).unwrap();
    let mut b = tar::Builder::new(Vec::new());
    for (name, data, mode) in
        std::iter::once(("pluxy-extension.json", m.as_slice(), 0o644)).chain(files.iter().copied())
    {
        let mut h = tar::Header::new_gnu();
        h.set_path(name).unwrap();
        h.set_size(data.len() as u64);
        h.set_mode(mode);
        h.set_entry_type(tar::EntryType::Regular);
        h.set_cksum();
        b.append(&h, data).unwrap();
    }
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(&b.into_inner().unwrap()).unwrap();
    gz.finish().unwrap()
}

fn linux_tool_bytes(tag: &str) -> Vec<u8> {
    format!("\x7fELF {tag}\n").into_bytes()
}

fn host_build(id: &str, version: &str, app: Value) -> Vec<u8> {
    native_archive_with(id, version, app, &[(TOOL, &tool_bytes(version), 0o755)])
}

fn linux_build(id: &str, version: &str, app: Value) -> Vec<u8> {
    native_archive_with(
        id,
        version,
        app,
        &[(LINUX_TOOL, &linux_tool_bytes(version), 0o755)],
    )
}

struct KeyRoots {
    publisher: String,
    source: String,
    keys: BTreeMap<String, ed25519_dalek::VerifyingKey>,
}
impl crate::artifact::PublisherKeys for KeyRoots {
    fn publisher_key(
        &self,
        source: &str,
        key_id: &str,
        publisher: &str,
    ) -> Result<ed25519_dalek::VerifyingKey, String> {
        match self.keys.get(key_id) {
            Some(k) if (source, publisher) == (&self.source, &self.publisher) => Ok(*k),
            _ => Err("unknown publisher key or changed source".into()),
        }
    }
}
impl Roots for KeyRoots {
    fn configured(&self) -> bool {
        true
    }
    fn curated(&self, source: &str) -> bool {
        source == self.source
    }
    fn reserved(&self, publisher: &str) -> bool {
        publisher == self.publisher
    }
}

struct WslIndex {
    d: Dirs,
    reg: PathBuf,
    keys: BTreeMap<String, ed25519_dalek::SigningKey>,
    packages: serde_json::Map<String, Value>,
}

impl WslIndex {
    fn new(root: &Path) -> WslIndex {
        let reg = root.join("reg");
        fs::create_dir_all(&reg).unwrap();
        WslIndex {
            d: dirs(root),
            reg,
            keys: [
                ("k1".to_string(), signing_key()),
                ("k2".to_string(), signing_key()),
            ]
            .into(),
            packages: serde_json::Map::new(),
        }
    }

    fn roots(&self) -> KeyRoots {
        KeyRoots {
            publisher: "pluxy".into(),
            source: self.reg.join("curated.json").display().to_string(),
            keys: self
                .keys
                .iter()
                .map(|(k, v)| (k.clone(), v.verifying_key()))
                .collect(),
        }
    }

    fn list(
        &mut self,
        id: &str,
        version: &str,
        platform: &str,
        bytes: &[u8],
        key_id: &str,
        signed_for: &str,
    ) {
        use ed25519_dalek::Signer;
        let file = format!(
            "{}-{version}-{}",
            id.replace('/', "_"),
            platform.replace('/', "_")
        );
        fs::write(self.reg.join(&file), bytes).unwrap();
        let key = &self.keys[key_id];
        let descriptor = serde_json::to_string(&serde_json::json!({
            "id": id, "version": version, "tier": "native", "platform": signed_for,
            "size": bytes.len(), "sha256": digest(bytes)}))
        .unwrap();
        let a = serde_json::json!({"url": file, "sha256": digest(bytes), "size": bytes.len(),
            "key_id": key_id, "public_key": hex(key.verifying_key().as_bytes()),
            "signature": hex(&key.sign(descriptor.as_bytes()).to_bytes()), "descriptor": descriptor});
        let releases = self
            .packages
            .entry(id)
            .or_insert(serde_json::json!({"releases": []}))["releases"]
            .as_array_mut()
            .unwrap();
        match releases.iter_mut().find(|r| r["version"] == version) {
            Some(r) => r["artifacts"][platform] = a,
            None => {
                releases.push(serde_json::json!({"version": version, "artifacts": {platform: a}}))
            }
        }
    }

    fn both(&mut self, id: &str, version: &str, linux: Option<Vec<u8>>) {
        self.list(
            id,
            version,
            &platform(),
            &host_build(id, version, Value::Null),
            "k1",
            &platform(),
        );
        if let Some(l) = linux {
            self.list(id, version, wsl_platform(), &l, "k1", wsl_platform());
        }
    }

    fn write(&self) {
        let index = serde_json::json!({"registry_version": 0, "packages": self.packages});
        fs::write(
            self.reg.join("curated.json"),
            serde_json::to_vec(&index).unwrap(),
        )
        .unwrap();
        fs::write(
            &self.d.registries,
            serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
                {"name": "curated", "url": self.reg.join("curated.json")}]}))
            .unwrap(),
        )
        .unwrap();
    }
}

fn install_enabled(c: &mut Catalog, id: &str, version: &str, roots: &dyn Roots) {
    let d = c.dirs.clone();
    let staged = stage_from_registry(&d, roots, "curated", id, Some(version)).unwrap();
    if c.swaps(id, &staged.release, roots) {
        let s = c.swap_update(staged, roots).unwrap();
        c.commit_swap(s, roots).unwrap();
        return;
    }
    c.commit(staged).unwrap();
    let a = candidate(c, id, roots).unwrap();
    c.admit_checked(&a, roots).unwrap();
}

fn stage_wsl(
    c: &Catalog,
    id: &str,
    platform: &str,
    roots: &dyn Roots,
) -> Result<LinuxCandidate, String> {
    let t = c.linux_target(id, platform, roots)?;
    stage_linux(&c.dirs, roots, &t)
}

fn install_wsl(c: &mut Catalog, id: &str, roots: &dyn Roots) -> Release {
    let l = stage_wsl(c, id, wsl_platform(), roots).unwrap();
    c.commit_linux(l, roots).unwrap();
    c.get(id).unwrap().linux[wsl_platform()].clone()
}

fn staging_names(d: &Dirs) -> BTreeSet<String> {
    fs::read_dir(d.staging())
        .map(|r| {
            r.flatten()
                .map(|e| e.file_name().into_string().unwrap())
                .collect()
        })
        .unwrap_or_default()
}

#[test]
fn environments_in_a_manifest_are_checked() {
    let parse = |app: Value| {
        let m = serde_json::json!({"manifest_version": 1, "id": "pluxy/tool", "version": "1",
            "app": app});
        validate(&serde_json::from_value::<Manifest>(m).unwrap()).map(|a| a.unwrap().environments)
    };
    let native = |envs: Value| {
        serde_json::json!({"version": 0, "tier": "native", "host_versions": [0],
            "programs": {"linux/amd64": "bin/tool"}, "environments": envs,
            "operations": [{"id": "inspect", "description": "Report",
                "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}],
            "state": {"version": 0, "readable_versions": [0]}})
    };
    assert_eq!(
        parse(native(serde_json::json!(["wsl"]))).unwrap(),
        Some(vec!["wsl".to_string()])
    );
    let mut none = native(Value::Null);
    none.as_object_mut().unwrap().remove("environments");
    assert_eq!(parse(none).unwrap(), None);
    let e = parse(native(serde_json::json!(["wsl", "docker"]))).unwrap_err();
    assert_eq!(
        e,
        "app.environments names docker, which this app does not know"
    );
    let e = parse(native(serde_json::json!(["wsl", "wsl"]))).unwrap_err();
    assert!(e.contains("names wsl twice"), "{e}");
    let web = serde_json::json!({"version": 0, "tier": "web", "host_versions": [0],
        "environments": ["wsl"]});
    let e = parse(web).unwrap_err();
    assert!(e.contains("web app cannot declare environments"), "{e}");
    let root = temp();
    let mut x = WslIndex::new(&root);
    x.both("pluxy/tool", "1.0.0", None);
    x.list(
        "pluxy/plain",
        "1.0.0",
        &platform(),
        &host_build(
            "pluxy/plain",
            "1.0.0",
            serde_json::json!({"environments": null}),
        ),
        "k1",
        &platform(),
    );
    x.write();
    let roots = x.roots();
    let mut c = Catalog::open(x.d.clone(), false, &roots);
    install_enabled(&mut c, "pluxy/tool", "1.0.0", &roots);
    install_enabled(&mut c, "pluxy/plain", "1.0.0", &roots);
    assert_eq!(c.get("pluxy/tool").unwrap().active.environments, ["wsl"]);
    assert!(c.runs_in_wsl("pluxy/tool"));
    assert!(!c.runs_in_wsl("pluxy/plain") && !c.runs_in_wsl("pluxy/none"));
    let saved: Value = serde_json::from_slice(&fs::read(x.d.catalog()).unwrap()).unwrap();
    assert!(saved["packages"]["pluxy/plain"]["active"]
        .get("environments")
        .is_none());
    assert!(saved["packages"]["pluxy/plain"].get("linux").is_none());
}

#[test]
fn a_linux_build_is_recorded_only_once_confirmed() {
    let root = temp();
    let mut x = WslIndex::new(&root);
    let l1 = linux_build("pluxy/tool", "1.0.0", Value::Null);
    x.both("pluxy/tool", "1.0.0", Some(l1.clone()));
    x.list(
        "pluxy/plain",
        "1.0.0",
        &platform(),
        &host_build(
            "pluxy/plain",
            "1.0.0",
            serde_json::json!({"environments": null}),
        ),
        "k1",
        &platform(),
    );
    x.list(
        "pluxy/plain",
        "1.0.0",
        wsl_platform(),
        &linux_build(
            "pluxy/plain",
            "1.0.0",
            serde_json::json!({"environments": null}),
        ),
        "k1",
        wsl_platform(),
    );
    x.write();
    let roots = x.roots();
    let d = x.d.clone();
    let mut c = Catalog::open(d.clone(), false, &roots);
    c.commit(stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some("1.0.0")).unwrap())
        .unwrap();
    let e = stage_wsl(&c, "pluxy/tool", wsl_platform(), &roots).unwrap_err();
    assert!(e.contains("disabled"), "{e}");
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    for bad in ["windows/amd64", "linux/386", "linux", ""] {
        let e = stage_wsl(&c, "pluxy/tool", bad, &roots).unwrap_err();
        assert!(e.contains("is not a platform WSL runs"), "{bad}: {e}");
    }
    let e = stage_wsl(&c, "pluxy/none", wsl_platform(), &roots).unwrap_err();
    assert!(e.contains("is not installed on this device"), "{e}");
    install_enabled(&mut c, "pluxy/plain", "1.0.0", &roots);
    let e = stage_wsl(&c, "pluxy/plain", wsl_platform(), &roots).unwrap_err();
    assert_eq!(e, "pluxy/plain does not run in WSL");
    let m = std::sync::Mutex::new(c);
    let e = admitted_linux_unlocked(&m, "pluxy/plain", wsl_platform(), &roots).unwrap_err();
    assert_eq!(e, "pluxy/plain does not run in WSL");
    let e = admitted_linux_unlocked(&m, "pluxy/tool", wsl_platform(), &roots).unwrap_err();
    assert_eq!(
        e,
        format!(
            "pluxy/tool's Linux build for {} is not installed: install it for WSL",
            wsl_platform()
        )
    );
    let mut c = m.into_inner().unwrap();
    let before = store_names(&d);

    let l = stage_wsl(&c, "pluxy/tool", wsl_platform(), &roots).unwrap();
    assert_eq!(
        (l.id(), l.version(), l.platform(), l.sha256()),
        ("pluxy/tool", "1.0.0", wsl_platform(), digest(&l1).as_str())
    );
    #[cfg(native_stack)]
    {
        let action = l.confirmation();
        assert_eq!(
            action.what,
            format!(
                "Install the Linux build of pluxy/tool 1.0.0 ({}, SHA-256 {}) to run it in WSL",
                wsl_platform(),
                digest(&l1)
            )
        );
        assert_eq!(action.chain.len(), 1);
        assert_eq!(action.chain[0].id, "main window");
        assert_eq!(
            (action.executor.id.as_str(), action.executor.digest.as_str()),
            ("pluxy/tool", digest(&l1).as_str())
        );
        assert!(action.native_tool && action.files.is_empty() && action.launch.is_none());
    }
    assert_eq!(staging_names(&d).len(), 1);
    drop(l);
    assert!(staging_names(&d).is_empty());
    assert!(c.get("pluxy/tool").unwrap().linux.is_empty());
    assert_eq!(store_names(&d), before);
    assert!(Catalog::open(d.clone(), false, &roots)
        .get("pluxy/tool")
        .unwrap()
        .linux
        .is_empty());

    let l = stage_wsl(&c, "pluxy/tool", wsl_platform(), &roots).unwrap();
    c.set_enabled("pluxy/tool", false, &roots).unwrap();
    let e = c.commit_linux(l, &roots).unwrap_err();
    assert!(e.contains("disabled"), "{e}");
    assert!(c.get("pluxy/tool").unwrap().linux.is_empty());
    assert!(staging_names(&d).is_empty());
    assert_eq!(store_names(&d), before);
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    #[cfg(unix)]
    {
        let l = stage_wsl(&c, "pluxy/tool", wsl_platform(), &roots).unwrap();
        thaw(&l.candidate.staged);
        let tool = l.candidate.staged.join("bin").join("tool-linux");
        fs::remove_file(&tool).unwrap();
        fs::write(&tool, "\x7fELF changed\n").unwrap();
        let e = c.commit_linux(l, &roots).unwrap_err();
        assert!(e.contains("changed since they were installed"), "{e}");
        assert!(c.get("pluxy/tool").unwrap().linux.is_empty());
        assert!(staging_names(&d).is_empty());
        assert_eq!(store_names(&d), before);
    }

    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    assert_eq!(
        (
            r.version.as_str(),
            r.sha256.as_str(),
            r.tier.as_str(),
            r.program.as_deref()
        ),
        ("1.0.0", digest(&l1).as_str(), "native", Some(LINUX_TOOL))
    );
    assert_eq!(r.signed.as_ref().unwrap().key_id, "k1");
    assert!(store_names(&d).contains(&digest(&l1)));
    assert!(staging_names(&d).is_empty());
    let c = Catalog::open(d.clone(), false, &roots);
    assert_eq!(c.get("pluxy/tool").unwrap().linux[wsl_platform()], r);
    let m = std::sync::Mutex::new(c);
    let a = admitted_linux_unlocked(&m, "pluxy/tool", wsl_platform(), &roots).unwrap();
    let dir = d.store().join(digest(&l1));
    assert_eq!(
        (a.id(), a.version(), a.sha256(), a.dir(), a.program()),
        (
            "pluxy/tool",
            "1.0.0",
            digest(&l1).as_str(),
            dir.as_path(),
            dir.join("bin").join("tool-linux").as_path()
        )
    );
    assert_eq!(a.program_sha256(), digest(&linux_tool_bytes("1.0.0")));
    assert_eq!(a.operations()[0].id, "inspect");
    let own = admitted_unlocked(&m, "pluxy/tool", &roots).unwrap();
    assert_eq!(own.program(), tool_in(&d.store().join(&own.sha256)));
    let other = if wsl_platform() == "linux/arm64" {
        "linux/amd64"
    } else {
        "linux/arm64"
    };
    let e = admitted_linux_unlocked(&m, "pluxy/tool", other, &roots).unwrap_err();
    assert!(
        e.contains("Linux build") && e.contains("is not installed"),
        "{e}"
    );
    let mut safe = Catalog::open(d.clone(), true, &roots);
    let e = safe
        .admitted_linux_record("pluxy/tool", wsl_platform(), &roots)
        .unwrap_err();
    assert!(e.contains("safe mode"), "{e}");
    let e = safe
        .linux_target("pluxy/tool", wsl_platform(), &roots)
        .unwrap_err();
    assert!(e.contains("safe mode"), "{e}");
    safe.safe_mode = false;
    safe.set_enabled("pluxy/tool", false, &roots).unwrap();
    let e = safe
        .admitted_linux_record("pluxy/tool", wsl_platform(), &roots)
        .unwrap_err();
    assert!(e.contains("disabled"), "{e}");
}

#[test]
fn a_linux_build_that_does_not_match_is_refused_and_leaves_nothing() {
    let root = temp();
    let mut x = WslIndex::new(&root);
    let p = wsl_platform();
    let mut cases: Vec<(&str, String)> = vec![];
    x.both("pluxy/version", "1.0.0", None);
    x.list(
        "pluxy/version",
        "1.1.0",
        p,
        &linux_build("pluxy/version", "1.1.0", Value::Null),
        "k1",
        p,
    );
    cases.push((
        "pluxy/version",
        format!("registry curated lists no pluxy/version 1.0.0 for {p}"),
    ));
    x.both("pluxy/missing", "1.0.0", None);
    cases.push((
        "pluxy/missing",
        format!("registry curated lists no pluxy/missing 1.0.0 for {p}"),
    ));
    x.both("pluxy/signer", "1.0.0", None);
    x.list(
        "pluxy/signer",
        "1.0.0",
        p,
        &linux_build("pluxy/signer", "1.0.0", Value::Null),
        "k2",
        p,
    );
    cases.push((
        "pluxy/signer",
        "signed by pluxy key k2, not by the signer of the installed release".into(),
    ));
    x.both(
        "pluxy/nowsl",
        "1.0.0",
        Some(linux_build(
            "pluxy/nowsl",
            "1.0.0",
            serde_json::json!({"environments": null}),
        )),
    );
    cases.push((
        "pluxy/nowsl",
        format!("pluxy/nowsl 1.0.0 for {p} does not run in WSL"),
    ));
    x.both(
        "pluxy/noprog",
        "1.0.0",
        Some(linux_build(
            "pluxy/noprog",
            "1.0.0",
            serde_json::json!({"programs": {platform(): TOOL}}),
        )),
    );
    cases.push(("pluxy/noprog", format!("1.0.0 has no program for {p}")));
    x.both("pluxy/mode", "1.0.0", None);
    x.list(
        "pluxy/mode",
        "1.0.0",
        p,
        &native_archive_with(
            "pluxy/mode",
            "1.0.0",
            Value::Null,
            &[(LINUX_TOOL, b"\x7fELF", 0o644)],
        ),
        "k1",
        p,
    );
    cases.push((
        "pluxy/mode",
        format!("program {LINUX_TOOL} is not an executable file"),
    ));
    x.both("pluxy/more", "1.0.0", Some(linux_build("pluxy/more", "1.0.0", serde_json::json!({"operations": [
        {"id": "inspect", "description": "Report its state", "input_schema": {"type": "object"}, "output_schema": {"type": "object"}},
        {"id": "wipe", "description": "Remove everything", "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}]}))));
    cases.push(("pluxy/more", "declares other operations".into()));
    x.both("pluxy/platform", "1.0.0", None);
    x.list(
        "pluxy/platform",
        "1.0.0",
        p,
        &linux_build("pluxy/platform", "1.0.0", Value::Null),
        "k1",
        &platform(),
    );
    cases.push((
        "pluxy/platform",
        "descriptor platform does not match".into(),
    ));
    x.both(
        "pluxy/tampered",
        "1.0.0",
        Some(linux_build("pluxy/tampered", "1.0.0", Value::Null)),
    );
    cases.push(("pluxy/tampered", "pluxy/tampered 1.0.0".into()));
    x.write();
    let tampered = x
        .reg
        .join(format!("pluxy_tampered-1.0.0-{}", p.replace('/', "_")));
    let mut b = fs::read(&tampered).unwrap();
    let last = b.len() - 1;
    b[last] ^= 1;
    fs::write(&tampered, b).unwrap();
    let roots = x.roots();
    let d = x.d.clone();
    let mut c = Catalog::open(d.clone(), false, &roots);
    for (id, _) in &cases {
        install_enabled(&mut c, id, "1.0.0", &roots);
    }
    let before = store_names(&d);
    for (id, want) in &cases {
        let e = stage_wsl(&c, id, p, &roots).map(|_| ()).unwrap_err();
        assert!(e.contains(want.as_str()), "{id}: {e}");
        assert!(c.get(id).unwrap().linux.is_empty(), "{id}");
        assert!(staging_names(&d).is_empty(), "{id}");
        assert_eq!(store_names(&d), before, "{id}");
    }
    x.both(
        "pluxy/tool",
        "1.0.0",
        Some(linux_build("pluxy/tool", "1.0.0", Value::Null)),
    );
    x.write();
    install_enabled(&mut c, "pluxy/tool", "1.0.0", &roots);
    install_wsl(&mut c, "pluxy/tool", &roots);
}

#[test]
fn a_linux_build_is_dropped_whenever_the_active_release_changes() {
    let root = temp();
    let mut x = WslIndex::new(&root);
    for v in ["1.0.0", "1.1.0"] {
        x.both(
            "pluxy/tool",
            v,
            Some(linux_build("pluxy/tool", v, Value::Null)),
        );
    }
    x.write();
    let roots = x.roots();
    let d = x.d.clone();
    let mut c = Catalog::open(d.clone(), false, &roots);
    let gone = |c: &Catalog, r: &Release| {
        let p = c.get("pluxy/tool").unwrap();
        assert!(p.linux.is_empty(), "{p:?}");
        assert!(!store_names(&c.dirs).contains(&r.sha256));
        let saved: Value = serde_json::from_slice(&fs::read(c.dirs.catalog()).unwrap()).unwrap();
        assert!(
            saved["packages"]["pluxy/tool"].get("linux").is_none(),
            "{saved}"
        );
    };
    install_enabled(&mut c, "pluxy/tool", "1.0.0", &roots);
    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    install_enabled(&mut c, "pluxy/tool", "1.1.0", &roots);
    gone(&c, &r);
    let e = admitted_linux_unlocked(
        &std::sync::Mutex::new(Catalog::open(d.clone(), false, &roots)),
        "pluxy/tool",
        wsl_platform(),
        &roots,
    )
    .unwrap_err();
    assert!(e.contains("is not installed: install it for WSL"), "{e}");
    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    assert_eq!(r.version, "1.1.0");
    let s = c.swap_rollback("pluxy/tool", &roots).unwrap();
    c.commit_swap(s, &roots).unwrap();
    gone(&c, &r);
    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    c.rollback("pluxy/tool").unwrap();
    gone(&c, &r);
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    c.set_enabled("pluxy/tool", false, &roots).unwrap();
    assert_eq!(c.get("pluxy/tool").unwrap().linux[wsl_platform()], r);
    c.commit(stage_from_registry(&d, &roots, "curated", "pluxy/tool", Some("1.0.0")).unwrap())
        .unwrap();
    gone(&c, &r);
    let a = candidate(&c, "pluxy/tool", &roots).unwrap();
    c.admit_checked(&a, &roots).unwrap();
    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    c.remove("pluxy/tool").unwrap();
    assert!(!store_names(&d).contains(&r.sha256));
}

#[test]
fn a_linux_build_is_checked_again_each_time_it_is_admitted() {
    let root = temp();
    let mut x = WslIndex::new(&root);
    x.both(
        "pluxy/tool",
        "1.0.0",
        Some(linux_build("pluxy/tool", "1.0.0", Value::Null)),
    );
    x.write();
    let roots = x.roots();
    let d = x.d.clone();
    let mut c = Catalog::open(d.clone(), false, &roots);
    install_enabled(&mut c, "pluxy/tool", "1.0.0", &roots);
    let r = install_wsl(&mut c, "pluxy/tool", &roots);
    let p = wsl_platform();
    c.admitted_linux_record("pluxy/tool", p, &roots).unwrap();
    let other = if p == "linux/arm64" {
        "linux/amd64"
    } else {
        "linux/arm64"
    };
    c.packages
        .get_mut("pluxy/tool")
        .unwrap()
        .linux
        .insert(other.into(), r.clone());
    let e = c
        .admitted_linux_record("pluxy/tool", other, &roots)
        .unwrap_err();
    assert!(e.contains("descriptor platform does not match"), "{e}");
    let mut old = r.clone();
    old.version = "0.9.0".into();
    c.packages
        .get_mut("pluxy/tool")
        .unwrap()
        .linux
        .insert(p.into(), old);
    let e = c
        .admitted_linux_record("pluxy/tool", p, &roots)
        .unwrap_err();
    assert!(e.contains("is not installed: install it for WSL"), "{e}");
    {
        use ed25519_dalek::Signer;
        let mut other_signer = r.clone();
        let s = other_signer.signed.as_mut().unwrap();
        let k2 = &x.keys["k2"];
        s.key_id = "k2".into();
        s.public_key = hex(k2.verifying_key().as_bytes());
        s.signature = hex(&k2.sign(s.descriptor.as_bytes()).to_bytes());
        c.packages
            .get_mut("pluxy/tool")
            .unwrap()
            .linux
            .insert(p.into(), other_signer);
        let e = c
            .admitted_linux_record("pluxy/tool", p, &roots)
            .unwrap_err();
        assert!(
            e.contains("is not signed by the signer of its active release"),
            "{e}"
        );
    }
    c.packages
        .get_mut("pluxy/tool")
        .unwrap()
        .linux
        .insert(p.into(), r.clone());
    let e = c
        .admitted_linux_record("pluxy/tool", p, &NoRoots)
        .unwrap_err();
    assert!(e.contains("not configured"), "{e}");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let m = std::sync::Mutex::new(c);
        admitted_linux_unlocked(&m, "pluxy/tool", p, &roots).unwrap();
        let dir = d.store().join(&r.sha256);
        thaw(&dir);
        let tool = dir.join("bin").join("tool-linux");
        fs::set_permissions(&tool, fs::Permissions::from_mode(0o755)).unwrap();
        fs::write(&tool, "\x7fELF changed\n").unwrap();
        let e = admitted_linux_unlocked(&m, "pluxy/tool", p, &roots).unwrap_err();
        assert!(e.contains("changed since they were installed"), "{e}");
        admitted_unlocked(&m, "pluxy/tool", &roots).unwrap();
    }
}

#[cfg(target_os = "macos")]
#[test]
fn the_store_passes_no_access_list_on() {
    let root = temp();
    let d = dirs(&root);
    fs::create_dir_all(d.store()).unwrap();
    let has = |p: &Path| crate::private_macos::has_entries(&fs::File::open(p).unwrap()).unwrap();
    for p in [&d.root, &d.store()] {
        crate::private_macos::add_entry(p, "everyone allow list,file_inherit,directory_inherit");
        assert!(has(p), "{}", p.display());
    }
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    let v1 = package("example/notes", "1.0.0");
    install(&mut c, &v1, local("n")).unwrap();
    for p in [&d.root, &d.store(), &d.store().join(digest(&v1))] {
        assert!(!has(p), "{}", p.display());
    }
}

#[test]
fn a_store_path_is_refused_for_every_name_windows_refuses() {
    for name in [
        "a.html.", "a.html ", "a<b.js", "a|b.js", "a?b.js", "a*b.js", "a\"b.js",
    ] {
        assert!(crate::vault::windows_refuses(name), "{name:?}");
        assert!(!store_path(&format!("pages/{name}")), "{name:?}");
    }
}

type Raw<'a> = (&'a str, u32, &'a [u8]);

fn entries_archive(entries: &[Raw]) -> Vec<u8> {
    let mut b = tar::Builder::new(Vec::new());
    for (name, mode, data) in entries {
        let mut h = tar::Header::new_gnu();
        h.set_path(name).unwrap();
        h.set_size(data.len() as u64);
        h.set_mode(*mode);
        h.set_cksum();
        b.append(&h, *data).unwrap();
    }
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(&b.into_inner().unwrap()).unwrap();
    gz.finish().unwrap()
}

#[test]
fn an_archive_is_unpacked_under_every_rule_the_other_unpackers_hold() {
    let cases: [(&str, Vec<Raw>, &str); 6] = [
        (
            "a trailing dot",
            vec![("pages/a.html.", 0o644, b"x")],
            "Windows cannot hold",
        ),
        (
            "an angle bracket",
            vec![("pages/a<b.js", 0o644, b"x")],
            "Windows cannot hold",
        ),
        (
            "a short name",
            vec![("pages/PAGES~1", 0o644, b"x")],
            "short (8.3) name",
        ),
        (
            "case twins",
            vec![("pages/a.js", 0o644, b"x"), ("pages/A.js", 0o644, b"y")],
            "differs only in case",
        ),
        (
            "setuid",
            vec![("pluxy-extension.json", 0o4755, b"x")],
            "setuid",
        ),
        ("sticky", vec![("pages/x.js", 0o1644, b"x")], "sticky"),
    ];
    for (what, entries, want) in cases {
        let root = temp();
        let dest = root.join("staged");
        let e = unpack(&entries_archive(&entries), &dest).unwrap_err();
        assert!(e.contains(want), "{what}: {e}");
    }
}

#[cfg(unix)]
#[test]
fn an_unpack_never_writes_through_a_link_in_its_folder() {
    let root = temp();
    let (dest, outside) = (root.join("staged"), root.join("outside"));
    fs::create_dir_all(&outside).unwrap();
    private_dir(&dest).unwrap();
    std::os::unix::fs::symlink(&outside, dest.join("pages")).unwrap();
    let archive = entries_archive(&[("pages/index.html", 0o644, b"x")]);
    assert!(unpack(&archive, &dest).is_err());
    assert_eq!(fs::read_dir(&outside).unwrap().count(), 0);
}

fn header_only_archive(size: u64) -> Vec<u8> {
    let mut h = tar::Header::new_ustar();
    h.set_path("big").unwrap();
    h.set_entry_type(tar::EntryType::Regular);
    h.set_mode(0o644);
    h.set_size(size);
    h.set_cksum();
    let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    gz.write_all(h.as_bytes()).unwrap();
    gz.finish().unwrap()
}

#[test]
fn the_header_allowance_is_on_the_stream_and_the_file_bytes_stay_at_the_old_cap() {
    let policy = archive_policy();
    assert!(policy.max_stream > MAX_UNPACKED + (1 << 20));
    let dest = temp();
    let over = header_only_archive(MAX_UNPACKED + 1);
    let e = unpack(&over, &dest).unwrap_err();
    assert!(
        e.contains(&format!("more than {} MiB", MAX_UNPACKED >> 20)),
        "{e}"
    );
    assert!(fs::read_dir(&dest).unwrap().next().is_none());
}

fn tools_registry(root: &Path, ids: &[&str]) -> (PathBuf, Vec<u8>) {
    let reg = root.join("app-tools");
    fs::create_dir_all(&reg).unwrap();
    let p = platform();
    let mut packages = serde_json::Map::new();
    for id in ids {
        let bytes = native_package(id, "1.0.0");
        let file = format!("{}.tar.gz", id.replace('/', "-"));
        fs::write(reg.join(&file), &bytes).unwrap();
        packages.insert(
            id.to_string(),
            serde_json::json!({"releases": [{"version": "1.0.0", "artifacts": {p.clone():
                {"url": file, "sha256": digest(&bytes), "size": bytes.len()}}}]}),
        );
    }
    let index =
        serde_json::to_vec(&serde_json::json!({"registry_version": 0, "packages": packages}))
            .unwrap();
    fs::write(reg.join("index.json"), &index).unwrap();
    (reg.join("index.json"), index)
}

fn with_bundled(root: &Path, index: &Path, stamp: &str) -> Dirs {
    Dirs {
        bundled: Some(Bundled::new(index.to_path_buf(), stamp)),
        ..dirs(root)
    }
}

#[test]
fn an_unverified_native_tool_is_admitted_only_after_its_consent_and_never_once_changed() {
    let root = temp();
    let (index, _) = tools_registry(&root, &["pluxy/tool"]);
    let d = with_bundled(&root, &index, "");
    fs::write(
        &d.registries,
        serde_json::to_vec(
            &serde_json::json!({"version": 0, "registries": [{"name": "tools", "url": index}]}),
        )
        .unwrap(),
    )
    .unwrap();
    let offered = offers(&d, &NoRoots).unwrap();
    assert_eq!(offered.len(), 1);
    assert_eq!(offered[0].name, "tools");
    assert_eq!(offered[0].packages[0].trust, Trust::Unverified);
    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    c.commit(stage_from_registry(&d, &NoRoots, "tools", "pluxy/tool", None).unwrap())
        .unwrap();
    let p = c.view(&NoRoots).packages.remove(0);
    assert_eq!(
        (p.trust, p.tier.as_str(), p.enabled, p.authorized),
        (Trust::Unverified, "native", false, false)
    );
    let e = c.admitted("pluxy/tool", &NoRoots).unwrap_err();
    assert!(e.contains("disabled"), "{e}");
    let a = candidate(&c, "pluxy/tool", &NoRoots).unwrap();
    assert_eq!(
        (a.trust(), a.signed(), a.public_key()),
        (Trust::Unverified, None, "")
    );
    #[cfg(native_stack)]
    {
        use crate::confirmation::{text, Callout, Tone};
        let words = a.enable_headline();
        assert_eq!(
            words.callout,
            Some(Callout {
                tone: Tone::Warn,
                text: text::UNVERIFIED.into()
            })
        );
        assert_eq!(words.facts[1], "from the tools list");
        assert!(words.effects.contains(&text::RUNS_AS_PROGRAM.to_string()));
        let mut confirmations =
            crate::confirmation::Confirmations::open(root.join("confirmations.json")).unwrap();
        let mut said = a.clone();
        said.summary = "It comes with this copy of pluxy. Signed by pluxy.".into();
        let mut prepared = confirmations.prepare_main(a.confirmation()).unwrap();
        prepared.set_words(said.enable_headline());
        let view = prepared.view();
        assert_eq!(
            view.summary,
            "The add-on says: \u{201c}It comes with this copy of pluxy. Signed by pluxy.\u{201d}"
        );
        assert_eq!(view.title, "Turn on the add-on \u{201c}pluxy/tool\u{201d}?");
        let shown = view.words();
        assert!(
            shown.find(text::UNVERIFIED).unwrap() < shown.find("The add-on says").unwrap(),
            "{shown}"
        );
        assert_eq!(prepared.unshown_facts(), Vec::<String>::new());
        let row = |label: &str| {
            view.details
                .iter()
                .find(|(l, _)| *l == label)
                .map(|(_, v)| v.clone())
        };
        assert_eq!(row(text::ROW_CHECKSUM).as_deref(), Some(a.sha256()));
        assert_eq!(row(text::ROW_FROM), Some(a.package().source));
        assert!(row(text::ROW_FROM).is_some_and(|s| s.contains("tools")));
        assert_eq!(row(text::ROW_SIGNED).as_deref(), Some("no one: unverified"));
        assert!(row(text::ROW_PROGRAM).is_some());
        assert!(row(text::ROW_ADD_ON).is_some_and(|s| s.contains("pluxy/tool")));
        let action = a.confirmation();
        assert!(action.native_tool);
        assert_eq!(action.executor.digest, a.sha256());
        assert_eq!(action.executor.signer, "none: unverified");
    }
    c.admit_checked(&a, &NoRoots).unwrap();
    let saved = c.get("pluxy/tool").unwrap().admission.clone().unwrap();
    assert_eq!(
        (
            saved.trust,
            saved.sha256.as_str(),
            saved.public_key.as_str()
        ),
        (Trust::Unverified, a.sha256(), "")
    );
    assert_eq!(c.admitted("pluxy/tool", &NoRoots).unwrap(), a);
    assert!(c.view(&NoRoots).packages[0].authorized);
    assert_eq!(
        Catalog::open(d.clone(), false, &NoRoots)
            .admitted("pluxy/tool", &NoRoots)
            .unwrap(),
        a
    );
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        thaw(&a.dir);
        let tool = a.dir.join("bin").join("tool");
        fs::set_permissions(&tool, fs::Permissions::from_mode(0o755)).unwrap();
        fs::write(&tool, "#!/bin/sh\necho changed\n").unwrap();
        let e = admitted_unlocked(&std::sync::Mutex::new(c), "pluxy/tool", &NoRoots).unwrap_err();
        assert!(e.contains("changed since they were installed"), "{e}");
    }
}

#[test]
fn a_tool_this_app_was_built_with_comes_with_pluxy_and_only_while_the_list_still_names_it() {
    let root = temp();
    let (index, bytes) = tools_registry(&root, &["pluxy/tool", "pluxy/other"]);
    let stamp = digest(&bytes);
    let d = with_bundled(&root, &index, &stamp);
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"version": 0, "registries": [
            {"name": "old-name", "url": index},
            {"name": BUNDLED, "url": root.join("elsewhere.json")},
            {"name": "kept", "url": root.join("nothing.json")}]}))
        .unwrap(),
    )
    .unwrap();
    let names: Vec<String> = registries(&d)
        .unwrap()
        .into_iter()
        .map(|r| r.name)
        .collect();
    assert_eq!(names, [BUNDLED, "kept"]);
    let offered = offers(&d, &NoRoots).unwrap();
    assert!(offered[0]
        .packages
        .iter()
        .all(|o| o.trust == Trust::Bundled && o.refused.is_none()));

    let mut c = Catalog::open(d.clone(), false, &NoRoots);
    c.commit(stage_from_registry(&d, &NoRoots, BUNDLED, "pluxy/tool", None).unwrap())
        .unwrap();
    assert_eq!(c.view(&NoRoots).packages[0].trust, Trust::Bundled);
    let a = candidate(&c, "pluxy/tool", &NoRoots).unwrap();
    assert_eq!(a.trust(), Trust::Bundled);
    #[cfg(native_stack)]
    assert_eq!(
        a.confirmation().executor.signer,
        "none: it comes with this copy of pluxy"
    );
    c.admit_checked(&a, &NoRoots).unwrap();
    assert_eq!(
        c.get("pluxy/tool")
            .unwrap()
            .admission
            .as_ref()
            .unwrap()
            .trust,
        Trust::Bundled
    );
    assert_eq!(c.admitted("pluxy/tool", &NoRoots).unwrap(), a);
    assert!(c.view(&NoRoots).packages[0].authorized);

    let mut changed = bytes.clone();
    changed.push(b'\n');
    fs::write(&index, &changed).unwrap();
    let e = c.admitted("pluxy/tool", &NoRoots).unwrap_err();
    assert!(e.contains("no longer comes with this copy of pluxy"), "{e}");
    let v = c.view(&NoRoots).packages.remove(0);
    assert_eq!(
        (v.trust, v.enabled, v.authorized),
        (Trust::Unverified, true, false)
    );
    assert!(!c.swaps("pluxy/tool", &c.get("pluxy/tool").unwrap().active, &NoRoots));
    let again = candidate(&c, "pluxy/tool", &NoRoots).unwrap();
    assert_eq!(again.trust(), Trust::Unverified);
    c.admit_checked(&again, &NoRoots).unwrap();
    assert_eq!(c.admitted("pluxy/tool", &NoRoots).unwrap(), again);
    assert!(c.view(&NoRoots).packages[0].authorized);
    let e = candidate(&c, "pluxy/tool", &NoRoots).unwrap_err();
    assert!(e.contains("enabled already"), "{e}");
    fs::write(&index, &bytes).unwrap();
    assert_eq!(c.admitted("pluxy/tool", &NoRoots).unwrap(), a);
    let v = c.view(&NoRoots).packages.remove(0);
    assert_eq!((v.trust, v.authorized), (Trust::Bundled, true));
    c.admit_checked(&a, &NoRoots).unwrap();

    for stamp in ["", &"0".repeat(64)] {
        let other = with_bundled(&root, &index, stamp);
        let names: Vec<String> = registries(&other)
            .unwrap()
            .into_iter()
            .map(|r| r.name)
            .collect();
        assert_eq!(names, ["old-name", BUNDLED, "kept"]);
        let c = Catalog::open(other.clone(), false, &NoRoots);
        let v = c.view(&NoRoots).packages.remove(0);
        assert_eq!((v.trust, v.authorized), (Trust::Unverified, false));
        let e = c.admitted("pluxy/tool", &NoRoots).unwrap_err();
        assert!(e.contains("no longer comes with this copy of pluxy"), "{e}");
        assert!(offers(&other, &NoRoots).unwrap()[0]
            .packages
            .iter()
            .all(|o| o.trust == Trust::Unverified));
    }
}

#[test]
fn a_consent_saved_before_tiers_reads_as_verified() {
    let saved: Admission = serde_json::from_value(serde_json::json!({
        "sha256": "aa", "installed_at": 1, "source": "s", "publisher": "pluxy",
        "key_id": "k", "public_key": "p", "host_contract": 0, "confirmed_at": 2
    }))
    .unwrap();
    assert_eq!(saved.trust, Trust::Verified);
}

#[test]
fn a_registry_is_the_same_source_under_another_name() {
    let r = |name: &str, index: &str| Source {
        kind: "registry".into(),
        name: name.into(),
        index: Some(index.into()),
    };
    assert!(r("local-build", "/x/index.json").same(&r(BUNDLED, "/x/index.json")));
    assert!(!r(BUNDLED, "/x/index.json").same(&r(BUNDLED, "/y/index.json")));
    assert!(!r(BUNDLED, "/x/index.json").same(&local("x")));
}

#[test]
fn rebuilt_bundled_tool_has_a_new_digest_at_the_same_version() {
    let root = temp();
    let id = "pluxy/tool";
    let (index, bytes) = tools_registry(&root, &[id]);
    let d = with_bundled(&root, &index, &digest(&bytes));
    let mut catalog = Catalog::open(d.clone(), false, &NoRoots);
    let old = stage_from_registry(&d, &NoRoots, BUNDLED, id, None).unwrap();
    let before = old.release.sha256.clone();
    catalog.commit(old).unwrap();
    drop(catalog);

    let rebuilt = native_archive(
        id,
        "1.0.0",
        serde_json::json!({"version": 0, "readable_versions": [0]}),
        TOOL,
        &tool_bytes("rebuilt"),
    );
    let mut next: Value = serde_json::from_slice(&bytes).unwrap();
    let artifact = &mut next["packages"][id]["releases"][0]["artifacts"][platform()];
    let file = index
        .parent()
        .unwrap()
        .join(artifact["url"].as_str().unwrap());
    let after = digest(&rebuilt);
    artifact["sha256"] = Value::String(after.to_uppercase());
    artifact["size"] = rebuilt.len().into();
    let body = serde_json::to_vec(&next).unwrap();
    fs::write(&index, &body).unwrap();
    let d = with_bundled(&root, &index, &digest(&body));
    let mut catalog = Catalog::open(d.clone(), false, &NoRoots);
    let listings = offers(&d, &NoRoots).unwrap();
    let offer = &listings[0].packages[0];
    assert_eq!(offer.versions, ["1.0.0"]);
    assert_eq!(offer.bundled_sha256.as_ref(), Some(&after));
    assert_ne!(before, after);
    let fetch = || stage_from_registry(&d, &NoRoots, BUNDLED, id, Some("1.0.0"));
    assert!(fetch().unwrap_err().contains("size or SHA-256 differs"));
    assert_eq!(catalog.get(id).unwrap().active.sha256, before);
    fs::write(file, rebuilt).unwrap();
    catalog.commit(fetch().unwrap()).unwrap();
    let installed = catalog.view(&NoRoots).packages.remove(0);
    assert_eq!(installed.active.sha256, after);
    assert_eq!(installed.last_good.unwrap().sha256, before);
    assert_eq!(installed.trust, Trust::Bundled);
    assert!(!installed.enabled && !installed.authorized);

    let mirror = root.join("mirror.json");
    fs::write(&mirror, body).unwrap();
    fs::write(
        &d.registries,
        serde_json::to_vec(&serde_json::json!({"registries": [{"name": "copy", "url": mirror}]}))
            .unwrap(),
    )
    .unwrap();
    let copy = offers(&d, &NoRoots).unwrap().remove(1).packages.remove(0);
    assert_eq!(copy.trust, Trust::Bundled);
    assert!(copy.bundled_sha256.is_none());

    fs::write(&index, bytes).unwrap();
    assert!(fetch().is_err());
    assert_eq!(catalog.get(id).unwrap().active.sha256, after);
}
