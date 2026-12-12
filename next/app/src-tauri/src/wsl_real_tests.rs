use super::*;
use crate::environments::Record;
use crate::spawn::Request;
use crate::vault::Vault;
use std::path::Path;

const CLAUDE_CODE: &str = "pluxy/claude-code";
const BASE_URL: &str = "http://127.0.0.1:41999";
const ORIGINAL: &str = "{\"theme\": \"light\"}\n";

fn var(name: &str) -> String {
    std::env::var(name).unwrap_or_else(|_| panic!("{name} is not set: run from the WSL job"))
}

fn distro() -> String {
    var("PLUXY_WSL_TEST_DISTRO")
}

fn wsl_version() -> u8 {
    var("PLUXY_WSL_TEST_VERSION").parse().unwrap()
}

fn wsl_exe() -> PathBuf {
    PathBuf::from(var("SystemRoot"))
        .join("System32")
        .join("wsl.exe")
}

fn wsl(args: &[&str]) -> (i32, String, String) {
    for attempt in 1..=5 {
        let out = std::process::Command::new(wsl_exe())
            .args(args)
            .env("WSL_UTF8", "1")
            .stdin(std::process::Stdio::null())
            .output()
            .unwrap();
        let (o, e) = (
            String::from_utf8_lossy(&out.stdout).into_owned(),
            String::from_utf8_lossy(&out.stderr).into_owned(),
        );
        let code = out.status.code().unwrap_or(-1);
        if code == -1 && (o.contains("0xd0000225") || e.contains("0xd0000225")) && attempt < 5 {
            eprintln!("retry: WSL refused a launch with 0xd0000225 ({attempt})");
            std::thread::sleep(Duration::from_secs(2));
            continue;
        }
        return (code, o, e);
    }
    unreachable!()
}

fn as_root(script: &str) -> String {
    let d = distro();
    let (code, out, err) = wsl(&["-d", &d, "-u", "root", "--exec", "/bin/sh", "-c", script]);
    assert_eq!(code, 0, "{script}: {out} {err}");
    out
}

fn processes(marker: &str) -> Vec<String> {
    let d = distro();
    let (code, out, err) = wsl(&[
        "-d", &d, "-u", "root", "--exec", "pgrep", "-a", "-f", "--", marker,
    ]);
    assert!(code == 0 || code == 1, "pgrep: {code} {out} {err}");
    out.lines().map(String::from).collect()
}

fn none_left(marker: &str) -> bool {
    let deadline = Instant::now() + Duration::from_secs(10);
    loop {
        if processes(marker).is_empty() {
            return true;
        }
        if Instant::now() >= deadline {
            return false;
        }
        std::thread::sleep(Duration::from_millis(500));
    }
}

fn stat(path: &str) -> String {
    as_root(&format!("stat -c '%U %a %F' '{path}'"))
        .trim()
        .to_string()
}

fn tag() -> String {
    let mut rnd = [0u8; 6];
    getrandom::fill(&mut rnd).unwrap();
    rnd.iter().map(|b| format!("{b:02x}")).collect()
}

fn record(user: &str, uid: u64, home: &str) -> Record {
    let d = distro();
    Record::from_check(
        &d,
        user,
        &json!({"distro": d, "user": user, "uid": uid, "home": home, "arch": "amd64",
            "wsl": wsl_version(), "automount": "/mnt/",
            "drives": [{"letter": "c", "path": "/mnt/c", "exec": true}]}),
        0,
    )
    .unwrap()
}

fn uid_of_bob() -> u64 {
    as_root("id -u bob").trim().parse().unwrap()
}

fn release(root: &Path, name: &str, program: &Path, file: &str, sha256: &str) -> Spec {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../../app-tools/claude-code/pluxy-extension.json");
    let dir = root.join(name);
    std::fs::create_dir_all(dir.join("bin")).unwrap();
    std::fs::copy(&manifest, dir.join("pluxy-extension.json")).unwrap();
    std::fs::copy(program, dir.join("bin").join(file)).unwrap();
    let dir = plain(std::fs::canonicalize(&dir).unwrap());
    let m: Value = serde_json::from_slice(&std::fs::read(&manifest).unwrap()).unwrap();
    let operations = m["app"]["operations"]
        .as_array()
        .unwrap()
        .iter()
        .map(|o| Operation {
            id: o["id"].as_str().unwrap().into(),
            input_schema: o["input_schema"].clone(),
            output_schema: o["output_schema"].clone(),
        })
        .collect();
    let program = dir.join("bin").join(file);
    Spec {
        id: CLAUDE_CODE.into(),
        sha256: sha256.into(),
        generation: 1,
        program_sha256: sha256_hex(&std::fs::read(&program).unwrap()),
        program,
        dir,
        operations,
        state_version: m["app"]["state"]["version"].as_i64().unwrap(),
        environment: Environment::Local,
        wsl: None,
    }
}

fn in_wsl(spec: &Spec, record: &Record) -> Spec {
    Spec {
        environment: record.environment(),
        wsl: Some(record.clone()),
        ..spec.clone()
    }
}

struct World {
    tag: String,
    folder: String,
    file: String,
    root: PathBuf,
    vault: Arc<Vault>,
    host: Host,
    state_was_there: bool,
    users: Mutex<Vec<String>>,
}

impl World {
    fn new(records: Vec<Record>) -> World {
        let tag = tag();
        let folder = format!("/home/bob/pluxy-real-{tag}");
        let file = format!("{folder}/settings.json");
        as_root(&format!(
            "set -e; install -d -o bob -g bob -m 755 '{folder}'; printf '%s' '{ORIGINAL}' > '{file}'; \
             chown bob:bob '{file}'; chmod 644 '{file}'"
        ));
        let state_was_there =
            as_root("test -e /home/bob/.local/state/pluxy && echo yes || echo no").trim() == "yes";
        let root = std::env::temp_dir().join(format!("pluxy-wsl-real-{tag}"));
        std::fs::create_dir_all(&root).unwrap();
        let root = plain(std::fs::canonicalize(&root).unwrap());
        let linux = release(
            &root,
            "linux",
            Path::new(&var("PLUXY_WSL_TEST_CLAUDE_CODE")),
            "claude-code",
            &"c1".repeat(32),
        );
        let windows = release(
            &root,
            "windows",
            Path::new(&var("PLUXY_WSL_TEST_CLAUDE_CODE_WINDOWS")),
            "claude-code.exe",
            &"c2".repeat(32),
        );
        let host = Host::for_tests(
            Box::new(move |i: &Instance| match &i.environment {
                Environment::Local if i.package == CLAUDE_CODE => Ok(windows.clone()),
                Environment::Wsl { .. } if i.package == CLAUDE_CODE => records
                    .iter()
                    .find(|r| r.environment() == i.environment)
                    .map(|r| in_wsl(&linux, r))
                    .ok_or_else(|| format!("{} is not set up", i.name())),
                _ => Err(format!("{} is not installed on this device", i.name())),
            }),
            Limits::default(),
        );
        let vault = Arc::new(Vault::open(root.join("vault")));
        host.set_private(Arc::clone(&vault) as Arc<dyn Private>);
        let (home, tools) = (root.join("home"), root.join("tools"));
        std::fs::create_dir_all(&home).unwrap();
        std::fs::create_dir_all(&tools).unwrap();
        host.set_tool_env(ToolEnv {
            home,
            tools,
            system: ToolEnv::system(),
            folders: Vec::new(),
        });
        World {
            tag,
            folder,
            file,
            root,
            vault,
            host,
            state_was_there,
            users: Mutex::default(),
        }
    }

    fn call(
        &self,
        instance: &Instance,
        op: &str,
        input: Value,
        secrets: &[(&str, &str)],
    ) -> Result<Value, CallError> {
        let context = Context {
            secrets: secrets
                .iter()
                .map(|(r, v)| (r.to_string(), v.to_string()))
                .collect(),
            ..Context::main()
        };
        self.host.run_call_with(
            self.host.begin_call(None).unwrap(),
            instance,
            op,
            input,
            Arc::new(context),
            Cancel::default(),
        )
    }

    fn ok(&self, instance: &Instance, op: &str, input: Value) -> Value {
        self.call(instance, op, input.clone(), &[])
            .unwrap_or_else(|e| panic!("{} {op} {input}: {e}", instance.name()))
    }

    fn preview(&self, instance: &Instance, file: &str) -> Value {
        self.ok(instance, "preview", json!({"targets": [{"file": file}]}))
    }

    fn apply(&self, instance: &Instance, file: &str, key: &str) -> Value {
        let mut input = json!({
            "base_url": BASE_URL,
            "opus": "claude-opus-5-5", "opus_1m": false,
            "sonnet": "claude-sonnet-5-5", "sonnet_1m": false,
            "haiku": "claude-haiku-5-5", "haiku_1m": false,
            "fable": "", "fable_1m": false,
            "startup_model": "opus", "subagent_model": "haiku",
            "max_context_tokens": 200000, "auto_compact_pct": 80,
            "disable_auto_compact": false,
        });
        let reference = format!("r-{}", "5e".repeat(16));
        input["targets"] = self.preview(instance, file)["targets"].clone();
        input["key"] = json!(reference);
        self.call(instance, "apply", input, &[(&reference, key)])
            .unwrap_or_else(|e| panic!("{} apply: {e}", instance.name()))
    }

    fn undo(&self, instance: &Instance, op: &str, file: &str) -> Value {
        let targets = self.preview(instance, file)["targets"].clone();
        self.ok(instance, op, json!({"targets": targets}))
    }

    fn vault_folders(&self) -> BTreeSet<String> {
        std::fs::read_dir(self.root.join("vault").join("packages"))
            .map(|d| {
                d.filter_map(|e| e.ok())
                    .map(|e| e.file_name().to_string_lossy().into_owned())
                    .collect()
            })
            .unwrap_or_default()
    }

    fn add_user(&self, name: &str, args: &str) {
        self.users.lock().unwrap().push(name.to_string());
        as_root(&format!("useradd {args} {name}"));
    }

    fn mark(&self) -> String {
        let m = format!("/tmp/pluxy-real-{}.mark", self.tag);
        as_root(&format!("touch '{m}'"));
        std::thread::sleep(Duration::from_millis(1100));
        m
    }
}

fn changed_since(mark: &str) -> String {
    as_root(&format!(
        "find /home /root -xdev \\( -newer '{mark}' -o -cnewer '{mark}' \\) -print"
    ))
}

impl Drop for World {
    fn drop(&mut self) {
        self.host.stop_all();
        let mut script = format!("rm -rf '{}' /tmp/pluxy-real-{}*", self.folder, self.tag);
        if !self.state_was_there {
            script.push_str("; rm -rf /home/bob/.local/state/pluxy");
        }
        for u in self.users.lock().unwrap_or_else(|e| e.into_inner()).iter() {
            script.push_str(&format!("; userdel {u}"));
        }
        let d = distro();
        let (code, out, err) = wsl(&["-d", &d, "-u", "root", "--exec", "/bin/sh", "-c", &script]);
        if code != 0 {
            eprintln!("cleaning up in {d} failed ({code}): {out} {err}");
        }
        let _ = std::fs::remove_dir_all(&self.root);
    }
}

fn instance_of(record: &Record) -> Instance {
    Instance {
        package: CLAUDE_CODE.into(),
        environment: record.environment(),
    }
}

fn local_folder() -> String {
    sha256_hex(CLAUDE_CODE.as_bytes())
}

fn wsl_folder(distro: &str, user: &str) -> String {
    let suffix = sha256_hex(format!("wsl\0{distro}\0{user}").as_bytes());
    format!("{}@{}", local_folder(), &suffix[..32])
}

#[test]
#[ignore = "needs a real WSL distribution (the WSL job)"]
fn wsl_real_claude_code_in_wsl_writes_as_bob_and_keeps_records_apart_from_the_local_instance() {
    let d = distro();
    let bob = record("bob", uid_of_bob(), "/home/bob");
    let w = World::new(vec![bob.clone()]);
    let in_wsl = instance_of(&bob);
    let local = Instance::local(CLAUDE_CODE);
    let data = "/home/bob/.local/state/pluxy/tools/pluxy/claude-code";
    assert_eq!(
        as_root(&format!("test -e {data} && echo yes || echo no")).trim(),
        "no",
        "claude-code's data folder in the distribution is there before the test"
    );
    let windows_file = w.root.join("home").join("settings.json");
    std::fs::write(&windows_file, ORIGINAL).unwrap();
    let windows_file_text = windows_file.to_str().unwrap().to_string();
    let read_wsl = || as_root(&format!("cat '{}'", w.file));
    let read_windows = || std::fs::read_to_string(&windows_file).unwrap();

    let v = w.preview(&in_wsl, &w.file);
    assert_eq!(v["targets"][0]["target"], w.file.as_str(), "{v}");
    assert_eq!(v["applied"], false, "{v}");
    assert_eq!(
        as_root(&format!("test -e {data} && echo yes || echo no")).trim(),
        "no",
        "a preview made the data folder"
    );
    assert!(w.vault_folders().is_empty(), "{:?}", w.vault_folders());

    let key = format!("sk-pluxy-wsl-real-{}", w.tag);
    let o = w.apply(&in_wsl, &w.file, &key);
    assert_eq!(o["outcome"], "applied", "{o}");
    assert_eq!(stat(&w.file), "bob 600 regular file");
    let text = read_wsl();
    assert!(
        text.contains(BASE_URL) && text.contains(&key) && text.contains("\"theme\""),
        "{text}"
    );
    assert_eq!(stat(data), "bob 700 directory");
    assert_eq!(
        w.vault_folders(),
        BTreeSet::from([wsl_folder(&d, "bob")]),
        "the WSL instance's records are not in its own vault folder"
    );
    let v = w.preview(&in_wsl, &w.file);
    assert_eq!(v["applied"], true, "{v}");
    assert_eq!(v["settings"]["state"], "configured", "{v}");
    assert_eq!(v["settings"]["key_set"], true, "{v}");

    let o = w.undo(&in_wsl, "clear", &w.file);
    assert_eq!(o["outcome"], "cleared", "{o}");
    let text = read_wsl();
    assert!(
        !text.contains(&key) && !text.contains(BASE_URL) && text.contains("\"theme\""),
        "{text}"
    );
    assert_eq!(w.preview(&in_wsl, &w.file)["applied"], false);

    let local_key = format!("sk-pluxy-local-real-{}", w.tag);
    let o = w.apply(&local, &windows_file_text, &local_key);
    assert_eq!(o["outcome"], "applied", "{o}");
    assert!(read_windows().contains(&local_key), "{}", read_windows());
    assert_eq!(
        w.vault_folders(),
        BTreeSet::from([local_folder(), wsl_folder(&d, "bob")])
    );

    let o = w.apply(&in_wsl, &w.file, &key);
    assert_eq!(o["outcome"], "applied", "{o}");
    assert!(read_wsl().contains(&key));
    let o = w.undo(&in_wsl, "restore", &w.file);
    assert_eq!(o["outcome"], "restored", "{o}");
    assert_eq!(read_wsl(), ORIGINAL);
    assert_eq!(stat(&w.file).split(' ').next(), Some("bob"));
    assert!(
        read_windows().contains(&local_key),
        "the WSL instance's restore reached the local file: {}",
        read_windows()
    );
    let o = w.undo(&local, "restore", &windows_file_text);
    assert_eq!(o["outcome"], "restored", "{o}");
    assert_eq!(read_windows(), ORIGINAL);
    assert_eq!(read_wsl(), ORIGINAL);

    let (j_wsl, j_local) = (
        w.vault.journals_in(&in_wsl).unwrap(),
        w.vault.journals_in(&local).unwrap(),
    );
    assert!(!j_wsl.is_empty() && !j_local.is_empty());
    assert!(j_wsl.iter().chain(&j_local).all(|j| j.outcome.is_some()));
    assert!(
        j_wsl.iter().all(|a| j_local.iter().all(|b| a.id != b.id)),
        "{j_wsl:?} {j_local:?}"
    );
    let marker = format!("pluxy-wsl-real-{}", w.tag);
    assert!(
        !processes(&marker).is_empty(),
        "no process of the WSL instance runs"
    );
    w.host.stop_all();
    assert!(none_left(&marker), "{:?}", processes(&marker));
}

fn refused_with_no_outside_effects(
    w: &World,
    record: &Record,
    bob: &Record,
    expected: &dyn Fn(&CallError, &Status),
) {
    let instance = instance_of(record);
    let mark = w.mark();
    let e = w
        .call(
            &instance,
            "preview",
            json!({"targets": [{"file": w.file}]}),
            &[],
        )
        .unwrap_err();
    let deadline = Instant::now() + Duration::from_secs(5);
    let mut status = w.host.status_in(&instance);
    while (status.pid.is_some() || status.log.is_empty()) && Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(100));
        status = w.host.status_in(&instance);
    }
    expected(&e, &status);
    assert_eq!(status.pid, None, "{status:?}");
    assert_eq!(
        changed_since(&mark),
        "",
        "files changed in the distribution"
    );
    let marker = format!("pluxy-wsl-real-{}", w.tag);
    assert!(none_left(&marker), "{:?}", processes(&marker));
    let suffix = format!("@{}", &wsl_folder(&record.distro, &record.user)[65..]);
    assert!(
        w.vault_folders().iter().all(|f| !f.ends_with(&suffix)),
        "{:?}",
        w.vault_folders()
    );
    let v = w.preview(&instance_of(bob), &w.file);
    assert_eq!(v["targets"][0]["target"], w.file.as_str(), "{v}");
}

#[test]
#[ignore = "needs a real WSL distribution (the WSL job)"]
fn wsl_real_a_user_missing_in_the_distribution_is_refused_with_no_outside_effects() {
    let uid = uid_of_bob();
    let bob = record("bob", uid, "/home/bob");
    let missing = record("pluxynosuchuser", uid + 100, "/home/pluxynosuchuser");
    let w = World::new(vec![bob.clone(), missing.clone()]);
    refused_with_no_outside_effects(&w, &missing, &bob, &|e, _| {
        assert!(e.message.contains("did not start: wsl.exe said "), "{e:?}");
        // WSL 1 says it with an error code of its own (`0xd000020c`).
        if wsl_version() == 2 {
            assert!(e.message.contains("User not found."), "{e:?}");
        }
    });
}

#[test]
#[ignore = "needs a real WSL distribution (the WSL job)"]
fn wsl_real_a_distribution_not_there_is_refused_with_no_outside_effects() {
    let bob = record("bob", uid_of_bob(), "/home/bob");
    let gone = Record {
        distro: "PluxyNoSuchDistro".into(),
        ..bob.clone()
    };
    let w = World::new(vec![bob.clone(), gone.clone()]);
    refused_with_no_outside_effects(&w, &gone, &bob, &|e, _| {
        assert!(
            e.message.contains(
                "did not start: wsl.exe said There is no distribution with the supplied name."
            ),
            "{e:?}"
        );
    });
}

#[test]
#[ignore = "needs a real WSL distribution (the WSL job)"]
fn wsl_real_a_record_naming_another_user_than_the_program_runs_as_is_refused_before_hello() {
    let d = distro();
    let uid = uid_of_bob();
    let bob = record("bob", uid, "/home/bob");
    let alias = format!("pluxyre{}", &tag()[..6]);
    let stale = record(&alias, uid, "/home/bob");
    let w = World::new(vec![bob.clone(), stale.clone()]);
    w.add_user(
        &alias,
        &format!("-o -u {uid} -g bob -M -N -d /nonexistent-{alias} -s /bin/sh"),
    );
    refused_with_no_outside_effects(&w, &stale, &bob, &|e, status| {
        assert_eq!(e.code, "extension_unavailable", "{e:?}");
        assert!(e.message.ends_with("exited as it started"), "{e:?}");
        let log = status.log.join("\n");
        assert!(
            log.contains(&format!("pluxy expected WSL {d}/{alias}, this is {d}/bob")),
            "{e:?} {status:?}"
        );
    });
}

struct NoValues;

impl crate::spawn::Values for NoValues {
    fn value(&self, _: &str, id: &str) -> Result<(String, Option<u64>), String> {
        Err(format!("no secret {id}"))
    }
    fn still(&self, _: &[crate::spawn::Given]) -> Result<(), String> {
        Ok(())
    }
}

#[test]
#[ignore = "needs a real WSL distribution (the WSL job)"]
fn wsl_real_a_managed_launch_through_wsl_exe_runs_as_bob_with_its_variable_and_ends_at_its_stop() {
    let d = distro();
    let t = tag();
    let folder = format!("/tmp/pluxy-real-{t}");
    let standin = format!("{folder}/standin");
    let seen = format!("{folder}/seen");
    let script = format!(
        "#!/bin/sh\n\
         {{ printf 'argv'; for a in \"$@\"; do printf ' [%s]' \"$a\"; done; printf '\\n'\n\
         printf 'cwd %s\\nuser %s\\nvar %s\\nwslenv %s\\nprofile %s\\n' \"$(pwd)\" \"$(id -un)\" \
         \"${{STANDIN_MODE-unset}}\" \"${{WSLENV-unset}}\" \"${{USERPROFILE-unset}}\"; }} > {seen}.part\n\
         mv {seen}.part {seen}\n\
         while :; do sleep 1; done\n"
    );
    let cleanup = OnDrop(|| {
        let (code, out, err) = wsl(&["-d", &d, "-u", "root", "--exec", "rm", "-rf", "--", &folder]);
        if code != 0 {
            eprintln!("cleaning up {folder} failed ({code}): {out} {err}");
        }
    });
    as_root(&format!(
        "set -e; install -d -o bob -g bob -m 700 {folder}; cat > {standin} <<'EOF'\n{script}EOF\n\
         chmod 755 {standin}"
    ));
    let (_, request) = crate::spawn::parse(
        &json!({"lifetime": "managed", "environment": {"set": {"STANDIN_MODE": format!("mode-{t}")}}}),
        &|_| false,
    )
    .unwrap();
    assert_eq!(
        request,
        Request {
            set: BTreeMap::from([("STANDIN_MODE".to_string(), format!("mode-{t}"))]),
            ..Request::default()
        }
    );
    let exe = wsl_exe();
    let profile = PathBuf::from(var("USERPROFILE"));
    let launch = Launch {
        opened: Box::new(crate::spawn::Plain {
            executable: std::fs::File::open(&exe).unwrap(),
            cwd: open_dir(&profile),
        }),
        named: exe,
        argv: [
            "-d",
            &d,
            "-u",
            "bob",
            "--cd",
            "/home/bob",
            "--exec",
            &standin,
            "a b",
            "\"q\"",
            "ü",
        ]
        .iter()
        .map(|s| s.to_string())
        .collect(),
        lifetime: Lifetime::Managed,
        request,
        secrets: vec![],
        stdin: None,
    };
    let rt = Runtimes::open(None, Box::new(NoValues));
    let _stop = OnDrop(|| rt.stop_all());
    let r = rt.start("pluxy/test", launch).unwrap();
    let id = r["runtime"].as_str().unwrap().to_string();
    let deadline = Instant::now() + Duration::from_secs(60);
    let said = loop {
        let out = as_root(&format!("cat {seen} 2>/dev/null || true"));
        if !out.is_empty() {
            break out;
        }
        assert!(Instant::now() < deadline, "the stand-in never started");
        std::thread::sleep(Duration::from_millis(500));
    };
    assert_eq!(
        said,
        format!(
            "argv [a b] [\"q\"] [ü]\ncwd /home/bob\nuser bob\nvar mode-{t}\n\
             wslenv STANDIN_MODE/u\nprofile unset\n"
        )
    );
    assert!(!processes(&standin).is_empty(), "the stand-in does not run");
    assert_eq!(rt.status("pluxy/test", &id).unwrap()["state"], "running");
    let s = rt.stop("pluxy/test", &id).unwrap();
    assert_eq!(s["state"], "exited", "{s}");
    assert!(none_left(&standin), "{:?}", processes(&standin));
    drop(cleanup);
}
