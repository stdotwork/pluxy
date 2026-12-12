use serde_json::{json, Value};
use std::io::{self, Read, Write};
#[cfg(unix)]
use std::sync::atomic::{AtomicI32, Ordering};
use std::time::Duration;

pub const CHILD: &str = "PLUXY_FIXTURE_CHILD";
pub const AGENT: &str = "pluxy-fixture-agent";
pub const HEARTBEAT: &str = "pluxy-fixture-heartbeat";
pub const HANDLE: &str = "pluxy-fixture-handle";
pub const RUN: &str = "pluxy-fixture-run";
pub const OPENED: &str = "pluxy-fixture-opened";

#[derive(Default)]
struct Mode {
    hello_sha256: Option<String>,
    silent: bool,
    extra_operation: Option<String>,
    crash_on: Option<String>,
    ignore_eof: bool,
    ignore_cancel: bool,
    stderr: Vec<String>,
    output: Option<Value>,
    #[cfg_attr(not(unix), allow(dead_code))]
    leave_group: bool,
    pad: Option<usize>,
    before_hello: bool,
    unknown_frame: bool,
    hello_versions: Option<Value>,
    state_version: Option<Value>,
    error_message: Option<String>,
    stderr_burst: usize,
    exit_after_describe: bool,
    describe_vault: Option<Value>,
    probe: Option<u64>,
    wsl_refuse: u64,
    wsl_refuse_stdout: bool,
    #[cfg_attr(not(unix), allow(dead_code))]
    wsl_refuse_late: bool,
}

impl Mode {
    fn read() -> Mode {
        let Some(v) = std::fs::read("fixture.json")
            .ok()
            .and_then(|b| serde_json::from_slice::<Value>(&b).ok())
        else {
            return Mode::default();
        };
        let s = |k: &str| v[k].as_str().map(String::from);
        Mode {
            hello_sha256: s("hello_sha256"),
            silent: v["silent"] == true,
            extra_operation: s("extra_operation"),
            crash_on: s("crash_on"),
            ignore_eof: v["ignore_eof"] == true,
            ignore_cancel: v["ignore_cancel"] == true,
            stderr: v["stderr"]
                .as_array()
                .map(|a| {
                    a.iter()
                        .filter_map(|l| l.as_str().map(String::from))
                        .collect()
                })
                .unwrap_or_default(),
            output: v.get("output").cloned(),
            leave_group: v["leave_group"] == true,
            pad: v["pad"].as_u64().map(|n| n as usize),
            before_hello: v["before_hello"] == true,
            unknown_frame: v["unknown_frame"] == true,
            hello_versions: v.get("hello_versions").cloned(),
            state_version: v.get("state_version").cloned(),
            error_message: s("error_message"),
            stderr_burst: v["stderr_burst"].as_u64().unwrap_or_default() as usize,
            exit_after_describe: v["exit_after_describe"] == true,
            describe_vault: v.get("describe_vault").cloned(),
            probe: v["probe"].as_u64(),
            wsl_refuse: v["wsl_refuse"].as_u64().unwrap_or_default(),
            wsl_refuse_stdout: v["wsl_refuse_stdout"] == true,
            wsl_refuse_late: v["wsl_refuse_late"] == true,
        }
    }
}

fn read_frame(r: &mut impl Read) -> Option<Value> {
    let mut len = [0u8; 4];
    r.read_exact(&mut len).ok()?;
    let n = u32::from_be_bytes(len) as usize;
    if n > 64 << 20 {
        return None;
    }
    let mut body = vec![0u8; n];
    r.read_exact(&mut body).ok()?;
    serde_json::from_slice(&body).ok()
}

fn write_frame(w: &mut impl Write, v: &Value) {
    let body = serde_json::to_vec(v).expect("a JSON value");
    let _ = w.write_all(&(body.len() as u32).to_be_bytes());
    let _ = w.write_all(&body);
    let _ = w.flush();
}

fn error(id: &Value, code: &str, message: &str) -> Value {
    json!({"type": "error", "id": id, "error": {"code": code, "message": message}})
}

#[cfg(windows)]
fn windows_seen(out: &mut Value) {
    use windows_sys::Win32::Storage::FileSystem::{GetFileType, FILE_TYPE_PIPE};
    use windows_sys::Win32::System::Console::{
        GetStdHandle, STD_ERROR_HANDLE, STD_INPUT_HANDLE, STD_OUTPUT_HANDLE,
    };
    let mut system = serde_json::Map::new();
    for k in ["APPDATA", "LOCALAPPDATA", "SystemRoot"] {
        let v = std::env::var_os(k).map(|v| v.to_string_lossy().into_owned());
        system.insert(k.into(), json!(v));
    }
    out["system"] = Value::Object(system);
    out["job"] = immediate_job();
    out["std_pipes"] = json!([STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, STD_ERROR_HANDLE]
        .map(|which| unsafe { GetFileType(GetStdHandle(which)) } == FILE_TYPE_PIPE));
}

#[cfg(windows)]
fn own_process() -> String {
    std::env::vars_os()
        .map(|(k, v)| format!("{}={}", k.to_string_lossy(), v.to_string_lossy()))
        .collect::<Vec<_>>()
        .join("\n")
}

#[cfg(windows)]
fn handle_path(value: u64) -> Option<String> {
    use windows_sys::Win32::Storage::FileSystem::{
        GetFileType, GetFinalPathNameByHandleW, FILE_TYPE_DISK,
    };
    let h = value as usize as windows_sys::Win32::Foundation::HANDLE;
    // Only a file on disk: asking a pipe's name can wait for a read on it.
    if unsafe { GetFileType(h) } != FILE_TYPE_DISK {
        return None;
    }
    let mut buf = vec![0u16; 1024];
    let n = unsafe { GetFinalPathNameByHandleW(h, buf.as_mut_ptr(), buf.len() as u32, 0) } as usize;
    (n > 0 && n < buf.len()).then(|| String::from_utf16_lossy(&buf[..n]))
}

#[cfg(windows)]
fn immediate_job() -> Value {
    use windows_sys::Win32::System::JobObjects::{
        JobObjectBasicProcessIdList, JobObjectExtendedLimitInformation, QueryInformationJobObject,
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };
    #[repr(C)]
    struct List {
        assigned: u32,
        listed: u32,
        ids: [usize; 64],
    }
    let mut list = List {
        assigned: 0,
        listed: 0,
        ids: [0; 64],
    };
    let ok = unsafe {
        QueryInformationJobObject(
            std::ptr::null_mut(),
            JobObjectBasicProcessIdList,
            (&mut list as *mut List).cast(),
            std::mem::size_of::<List>() as u32,
            std::ptr::null_mut(),
        )
    };
    if ok == 0 {
        return json!({"error": format!("its job's processes: {}", io::Error::last_os_error())});
    }
    let mut limits: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = unsafe { std::mem::zeroed() };
    let ok = unsafe {
        QueryInformationJobObject(
            std::ptr::null_mut(),
            JobObjectExtendedLimitInformation,
            (&mut limits as *mut JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast(),
            std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
            std::ptr::null_mut(),
        )
    };
    if ok == 0 {
        return json!({"error": format!("its job's limits: {}", io::Error::last_os_error())});
    }
    let listed = (list.listed as usize).min(list.ids.len());
    let members: Vec<Value> = list.ids[..listed]
        .iter()
        .map(|&pid| json!({"pid": pid, "image": image(pid as u32)}))
        .collect();
    json!({
        "assigned": list.assigned,
        "members": members,
        "kill_on_close": limits.BasicLimitInformation.LimitFlags & JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE != 0,
    })
}

#[cfg(windows)]
fn image(pid: u32) -> Option<String> {
    use windows_sys::Win32::Foundation::CloseHandle;
    use windows_sys::Win32::System::Threading::{
        OpenProcess, QueryFullProcessImageNameW, PROCESS_NAME_WIN32,
        PROCESS_QUERY_LIMITED_INFORMATION,
    };
    let h = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid) };
    if h.is_null() {
        return None;
    }
    let mut buf = vec![0u16; 32768];
    let mut len = buf.len() as u32;
    let ok =
        unsafe { QueryFullProcessImageNameW(h, PROCESS_NAME_WIN32, buf.as_mut_ptr(), &mut len) };
    unsafe { CloseHandle(h) };
    (ok != 0).then(|| String::from_utf16_lossy(&buf[..len as usize]))
}

fn fds() -> Vec<u32> {
    #[cfg(target_os = "macos")]
    {
        let mut out: Vec<u32> = std::fs::read_dir("/dev/fd")
            .map(|d| {
                d.filter_map(|e| e.ok())
                    .filter_map(|e| e.file_name().to_str()?.parse().ok())
                    .collect()
            })
            .unwrap_or_default();
        out.retain(|fd| unsafe { libc::fcntl(*fd as i32, libc::F_GETFD) } != -1);
        out.sort();
        return out;
    }
    #[allow(unreachable_code)]
    let mut out: Vec<u32> = std::fs::read_dir("/proc/self/fd")
        .map(|d| {
            d.filter_map(|e| e.ok())
                .filter_map(|e| e.file_name().to_str()?.parse().ok())
                .collect()
        })
        .unwrap_or_default();
    out.retain(|fd| std::fs::read_link(format!("/proc/self/fd/{fd}")).is_ok());
    out.sort();
    out
}

fn sleep_forever() -> ! {
    loop {
        std::thread::sleep(Duration::from_secs(3600));
    }
}

fn put(path: &str, text: String) {
    let tmp = format!("{path}.tmp");
    if std::fs::write(&tmp, text).is_ok() {
        let _ = std::fs::rename(&tmp, path);
    }
}

fn until_stop(path: &str) -> ! {
    let stop = std::path::Path::new(path).with_file_name("stop");
    #[cfg(not(target_os = "linux"))]
    let (beat, mut n) = (format!("{path}.{}.beat", std::process::id()), 0u64);
    loop {
        if stop.exists() {
            std::process::exit(0);
        }
        #[cfg(not(target_os = "linux"))]
        {
            n += 1;
            put(&beat, n.to_string());
        }
        std::thread::sleep(Duration::from_millis(50));
    }
}

fn probe(n: u64) -> Value {
    #[cfg(unix)]
    {
        let mut st: libc::stat = unsafe { std::mem::zeroed() };
        if unsafe { libc::fstat(n as libc::c_int, &mut st) } != 0 {
            return Value::Null;
        }
        json!(format!("{}:{}", st.st_dev, st.st_ino))
    }
    #[cfg(windows)]
    {
        let mut buf = [0u8; 64];
        let mut got = 0u32;
        let ok = unsafe {
            windows_sys::Win32::System::Pipes::PeekNamedPipe(
                n as usize as windows_sys::Win32::Foundation::HANDLE,
                buf.as_mut_ptr().cast(),
                buf.len() as u32,
                &mut got,
                std::ptr::null_mut(),
                std::ptr::null_mut(),
            )
        };
        if ok == 0 {
            return Value::Null;
        }
        json!(String::from_utf8_lossy(&buf[..got as usize]))
    }
}

#[cfg(windows)]
pub fn created(process: windows_sys::Win32::Foundation::HANDLE) -> Option<u64> {
    use windows_sys::Win32::Foundation::FILETIME;
    let zero = || FILETIME {
        dwLowDateTime: 0,
        dwHighDateTime: 0,
    };
    let (mut created, mut exited, mut kernel, mut user) = (zero(), zero(), zero(), zero());
    let ok = unsafe {
        windows_sys::Win32::System::Threading::GetProcessTimes(
            process,
            &mut created,
            &mut exited,
            &mut kernel,
            &mut user,
        )
    };
    (ok != 0).then(|| (u64::from(created.dwHighDateTime) << 32) | u64::from(created.dwLowDateTime))
}

#[cfg(unix)]
static TERM_FILE: std::sync::OnceLock<std::ffi::CString> = std::sync::OnceLock::new();
#[cfg(unix)]
static IGNORE_TERM: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);
#[cfg(windows)]
static TERM_PATH: std::sync::OnceLock<(String, bool)> = std::sync::OnceLock::new();

#[cfg(unix)]
extern "C" fn on_heartbeat_term(_: libc::c_int) {
    unsafe {
        if let Some(p) = TERM_FILE.get() {
            let fd = libc::open(
                p.as_ptr(),
                libc::O_WRONLY | libc::O_CREAT | libc::O_CLOEXEC,
                0o600,
            );
            if fd >= 0 {
                libc::close(fd);
            }
        }
        if !IGNORE_TERM.load(std::sync::atomic::Ordering::SeqCst) {
            libc::_exit(0);
        }
    }
}

#[cfg(windows)]
unsafe extern "system" fn on_heartbeat_ctrl(kind: u32) -> windows_sys::core::BOOL {
    if kind != windows_sys::Win32::System::Console::CTRL_BREAK_EVENT {
        return 0;
    }
    if let Some((p, ignore)) = TERM_PATH.get() {
        let _ = std::fs::write(p, "");
        if !ignore {
            std::process::exit(0);
        }
    }
    1
}

pub fn heartbeat(args: &[String]) -> ! {
    let Some(file) = args.get(2).cloned() else {
        std::process::exit(2);
    };
    let ignore = args.iter().any(|a| a == "ignore");
    let term = format!("{file}.term");
    #[cfg(unix)]
    unsafe {
        let _ = TERM_FILE.set(std::ffi::CString::new(term).unwrap_or_default());
        IGNORE_TERM.store(ignore, std::sync::atomic::Ordering::SeqCst);
        libc::signal(
            libc::SIGTERM,
            on_heartbeat_term as *const () as libc::sighandler_t,
        );
    }
    #[cfg(windows)]
    unsafe {
        let _ = TERM_PATH.set((term, ignore));
        windows_sys::Win32::System::Console::SetConsoleCtrlHandler(Some(on_heartbeat_ctrl), 1);
    }
    if args.iter().skip(3).any(|a| a == "child") {
        if let Ok(exe) = std::env::current_exe() {
            let mut c = std::process::Command::new(exe);
            c.arg(HEARTBEAT).arg(format!("{file}.child"));
            if ignore {
                c.arg("ignore");
            }
            let _ = c
                .stdin(std::process::Stdio::null())
                .stdout(std::process::Stdio::null())
                .stderr(std::process::Stdio::null())
                .spawn();
        }
    }
    let env: serde_json::Map<String, Value> = std::env::vars_os()
        .map(|(k, v)| {
            (
                k.to_string_lossy().into_owned(),
                json!(v.to_string_lossy().into_owned()),
            )
        })
        .collect();
    let probed = args
        .iter()
        .skip(3)
        .find_map(|a| a.strip_prefix("probe=")?.parse().ok())
        .map(probe);
    #[cfg(windows)]
    let created = created(unsafe { windows_sys::Win32::System::Threading::GetCurrentProcess() });
    #[cfg(not(windows))]
    let created: Option<u64> = None;
    let seen = json!({
        "pid": std::process::id(),
        "created": created,
        "argv": std::env::args_os().map(|a| a.to_string_lossy().into_owned()).collect::<Vec<_>>(),
        "cwd": std::env::current_dir().ok(),
        "env": env,
        "probe": probed,
    });
    put(&format!("{file}.json"), seen.to_string());
    let stop = format!("{file}.stop");
    let mut n: u64 = 0;
    loop {
        if std::path::Path::new(&stop).exists() {
            std::process::exit(0);
        }
        n += 1;
        put(&file, n.to_string());
        std::thread::sleep(Duration::from_millis(50));
    }
}

fn relay(input: &mut impl Read, output: &mut impl Write, f: &Value, n: u64) -> Value {
    let own = format!("o-{n}");
    let mut call = json!({
        "type": "call",
        "id": own,
        "for": f["input"].get("for").cloned().unwrap_or_else(|| f["id"].clone()),
        "package": f["input"]["package"],
        "op": f["input"]["op"],
        "input": f["input"]["input"],
    });
    if let Some(field) = f["input"]["key_as"].as_str() {
        call["input"][field] = f["input"]["key"].clone();
    }
    if let (Some(extra), Some(frame)) = (f["input"]["extra"].as_object(), call.as_object_mut()) {
        for (k, v) in extra {
            frame.insert(k.clone(), v.clone());
        }
    }
    let rid = call["id"].clone();
    write_frame(output, &call);
    while let Some(m) = read_frame(input) {
        match m["type"].as_str() {
            Some("result") if m["id"] == rid => return json!({"output": m["output"]}),
            Some("error") if m["id"] == rid => return json!({"error": m["error"]}),
            Some("cancel") if m["id"] == f["id"] => {
                write_frame(output, &json!({"type": "cancel", "id": rid}));
            }
            _ => {}
        }
    }
    json!({"error": {"code": "extension_unavailable", "message": "the host closed the pipe"}})
}

fn export(input: &mut impl Read, output: &mut impl Write, f: &Value, asked: &mut u64) -> Value {
    use base64::Engine;
    let i = &f["input"];
    let bytes = std::fs::read(i["source"].as_str().unwrap_or_default()).unwrap_or_default();
    let chunk = i["chunk"].as_u64().unwrap_or(700_000).max(1) as usize;
    let mut files = |input: &mut dyn Read, op: &str, body: Value| {
        *asked += 1;
        let mut input = input;
        ask(
            &mut input,
            &mut *output,
            json!({"type": "files", "id": format!("v-{asked}"), "for": f["id"], "op": op, "input": body}),
        )
    };
    let mut appended = Vec::new();
    let b64 = base64::engine::general_purpose::STANDARD;
    for (n, part) in bytes.chunks(chunk).enumerate() {
        let a = files(
            input,
            "append",
            json!({"offset": n * chunk, "data": b64.encode(part)}),
        );
        let refused = a.get("error").is_some();
        appended.push(a);
        if refused && i["save_anyway"] != true {
            return json!({"appended": appended});
        }
        if refused {
            break;
        }
    }
    let mut save = json!({"name": i["name"]});
    if let (Some(s), Some(extra)) = (save.as_object_mut(), i["extra"].as_object()) {
        s.extend(extra.clone());
    }
    let answer = files(input, "save", save.clone());
    let again = if i["again"] == true {
        files(input, "save", save)
    } else {
        Value::Null
    };
    json!({"appended": appended, "answer": answer, "again": again})
}

fn ask(input: &mut impl Read, output: &mut impl Write, frame: Value) -> Value {
    let rid = frame["id"].clone();
    write_frame(output, &frame);
    while let Some(m) = read_frame(input) {
        match m["type"].as_str() {
            Some("result") if m["id"] == rid => return json!({"output": m["output"]}),
            Some("error") if m["id"] == rid => return json!({"error": m["error"]}),
            _ => {}
        }
    }
    json!({"error": {"code": "extension_unavailable", "message": "the host closed the pipe"}})
}

fn until_cancelled(input: &mut impl Read, output: &mut impl Write, id: &Value, acked: &mut u64) {
    while let Some(m) = read_frame(input) {
        match m["type"].as_str() {
            Some("ack") if m["id"] == *id => *acked = m["seq"].as_u64().unwrap_or(*acked),
            Some("cancel") if m["id"] == *id => {
                write_frame(output, &error(id, "cancelled", "the job was cancelled"));
                return;
            }
            _ => {}
        }
    }
}

fn scan(input: &mut impl Read, output: &mut impl Write, f: &Value) {
    let id = f["id"].clone();
    let window = f["job"]["window"].as_u64().unwrap_or(0);
    let count = f["input"]["count"].as_u64().unwrap_or(0);
    let hold = f["input"]["hold"].clone();
    let batch = |n: u64| json!({"type": "progress", "id": id, "value": {"n": n, "item": format!("item-{n}"), "hold": hold}});
    let (mut sent, mut acked, mut max_unacked) = (0u64, 0u64, 0u64);
    if window == 0 {
        return write_frame(
            output,
            &error(&id, "invalid_request", "scan runs only as a job"),
        );
    }
    match f["input"]["mode"].as_str().unwrap_or_default() {
        "flood" => {
            for n in 1..=window * 2 + 1 {
                write_frame(output, &batch(n));
            }
            return until_cancelled(input, output, &id, &mut acked);
        }
        "forge" => {
            let mut b = batch(1);
            b["source"] = json!({"package": "pluxy/jobs-other"});
            write_frame(output, &b);
            return until_cancelled(input, output, &id, &mut acked);
        }
        "big" => {
            let mut b = batch(1);
            b["value"]["pad"] = json!("x".repeat(60 << 10));
            write_frame(output, &b);
            return until_cancelled(input, output, &id, &mut acked);
        }
        "wait" => {
            write_frame(output, &batch(1));
            return until_cancelled(input, output, &id, &mut acked);
        }
        _ => {}
    }
    fn next(input: &mut impl Read, output: &mut impl Write, id: &Value, acked: &mut u64) -> bool {
        match read_frame(input) {
            Some(m) if m["type"] == "ack" && m["id"] == *id => {
                *acked = m["seq"].as_u64().unwrap_or(*acked);
                true
            }
            Some(m) if m["type"] == "cancel" && m["id"] == *id => {
                write_frame(output, &error(id, "cancelled", "the job was cancelled"));
                false
            }
            Some(_) => true,
            None => std::process::exit(0),
        }
    }
    for n in 1..=count {
        while sent - acked >= window {
            if !next(input, output, &id, &mut acked) {
                return;
            }
        }
        write_frame(output, &batch(n));
        sent += 1;
        max_unacked = max_unacked.max(sent - acked);
    }
    while acked < sent {
        if !next(input, output, &id, &mut acked) {
            return;
        }
    }
    write_frame(
        output,
        &json!({"type": "result", "id": id, "output": {"sent": sent, "acked": acked,
            "max_unacked": max_unacked, "window": window}}),
    );
}

fn sha256_hex(b: &[u8]) -> String {
    use sha2::{Digest, Sha256};
    Sha256::digest(b)
        .iter()
        .map(|x| format!("{x:02x}"))
        .collect()
}

fn delivered(f: &Value, field: &str) -> Option<String> {
    let reference = f["input"][field].as_str()?;
    f["secrets"][reference].as_str().map(String::from)
}

fn serve(base: &str, key: &str) -> u16 {
    use std::io::BufRead;
    let Some(addr) = base.strip_prefix("http://") else {
        return 0;
    };
    let Ok(mut s) = std::net::TcpStream::connect(addr) else {
        return 0;
    };
    let _ = s.set_read_timeout(Some(Duration::from_secs(10)));
    let req = format!(
        "GET /v1/models HTTP/1.1\r\nHost: {addr}\r\nAuthorization: Bearer {key}\r\nConnection: close\r\n\r\n"
    );
    if s.write_all(req.as_bytes()).is_err() {
        return 0;
    }
    let mut line = String::new();
    if io::BufReader::new(s).read_line(&mut line).is_err() {
        return 0;
    }
    line.split(' ')
        .nth(1)
        .and_then(|c| c.parse().ok())
        .unwrap_or(0)
}

fn apply(
    input: &mut impl Read,
    output: &mut impl Write,
    f: &Value,
    n: &mut u64,
    last_key: &mut Value,
) -> Value {
    let mut next = || {
        *n += 1;
        format!("v-{n}")
    };
    let i = &f["input"];
    let Some(key) = delivered(f, "key") else {
        return error(
            &f["id"],
            "invalid_request",
            "no secret was delivered for key",
        );
    };
    *last_key = json!(key);
    let file = std::path::PathBuf::from(i["file"].as_str().unwrap_or_default());
    let old = std::fs::read(&file).unwrap_or_default();
    use base64::Engine;
    let backup = ask(
        input,
        output,
        json!({"type": "vault", "id": next(), "for": f["id"], "op": "backup.put",
            "label": "original", "data": base64::engine::general_purpose::STANDARD.encode(&old)}),
    );
    let content = format!("key={key}\n");
    let journal = ask(
        input,
        output,
        json!({"type": "vault", "id": next(), "for": f["id"], "op": "journal.begin",
            "intent": {"file": file, "sha256": sha256_hex(content.as_bytes()),
                "leave_open": i["leave_open"] == true}}),
    );
    let Some(j) = journal["output"]["journal"].as_str().map(String::from) else {
        return error(&f["id"], "internal", &format!("journal.begin: {journal}"));
    };
    if i["crash_before"] == true {
        std::process::exit(3);
    }
    let tmp = file.with_extension("tmp");
    let writes = file.with_extension("writes");
    let count: u64 = std::fs::read_to_string(&writes)
        .ok()
        .and_then(|s| s.trim().parse().ok())
        .unwrap_or(0);
    if std::fs::write(&tmp, &content).is_err()
        || std::fs::rename(&tmp, &file).is_err()
        || std::fs::write(&writes, format!("{}", count + 1)).is_err()
    {
        return error(&f["id"], "internal", "could not write the file");
    }
    eprintln!("writer: applied key {key} to {}", file.display());
    if i["crash"] == true {
        std::process::exit(3);
    }
    let commit = ask(
        input,
        output,
        json!({"type": "vault", "id": next(), "for": f["id"], "op": "journal.commit", "journal": j}),
    );
    if let Some(path) = i["leak"].as_str() {
        let _ = std::fs::write(path, i["key"].as_str().unwrap_or_default());
    }
    let mut answer = Value::Null;
    if let Some(fw) = i.get("forward").filter(|v| v.is_object()) {
        let reference = if fw["raw"] == true {
            json!(key)
        } else if let Some(p) = fw["key_from"].as_str() {
            json!(std::fs::read_to_string(p).unwrap_or_default())
        } else {
            i["key"].clone()
        };
        let mut call_input = fw["input"].clone();
        if !call_input.is_object() {
            call_input = json!({});
        }
        call_input["key"] = reference;
        answer = ask(
            input,
            output,
            json!({"type": "call", "id": next(), "for": f["id"], "package": fw["package"],
                "op": fw["op"], "input": call_input}),
        );
    }
    json!({"type": "result", "id": f["id"], "output": {"written": true, "echo": key,
        "backup": backup, "journal": journal, "commit": commit, "answer": answer,
        "chain": f["chain"]}})
}

fn reconcile(input: &mut impl Read, output: &mut impl Write, d: &Value, n: &mut u64) -> Value {
    let mut done = Vec::new();
    for j in d["journals"].as_array().into_iter().flatten() {
        if j["intent"]["leave_open"] == true {
            continue;
        }
        let file = j["intent"]["file"].as_str().unwrap_or_default();
        let now = std::fs::read(file).unwrap_or_default();
        let outcome = if sha256_hex(&now) == j["intent"]["sha256"].as_str().unwrap_or_default() {
            "committed"
        } else {
            "rolled_back"
        };
        *n += 1;
        let reply = ask(
            input,
            output,
            json!({"type": "vault", "id": format!("v-{n}"), "for": d["id"], "op": "journal.end",
                "journal": j["id"], "outcome": outcome}),
        );
        done.push(json!({"journal": j["id"], "outcome": outcome, "reply": reply}));
    }
    json!(done)
}

#[cfg(unix)]
static CHILD_PID: AtomicI32 = AtomicI32::new(0);

#[cfg(unix)]
extern "C" fn on_term(_: libc::c_int) {
    let child = CHILD_PID.load(Ordering::SeqCst);
    unsafe {
        if child > 0 {
            libc::kill(child, libc::SIGKILL);
        }
        libc::_exit(143);
    }
}

fn exit(child: &mut Option<std::process::Child>) -> ! {
    if let Some(c) = child {
        let _ = c.kill();
        let _ = c.wait();
    }
    std::process::exit(0);
}

fn pdeathsig() -> i64 {
    #[cfg(target_os = "linux")]
    {
        let mut sig: libc::c_int = 0;
        unsafe { libc::prctl(libc::PR_GET_PDEATHSIG, &mut sig as *mut libc::c_int) };
        i64::from(sig)
    }
    #[cfg(not(target_os = "linux"))]
    {
        0
    }
}

#[cfg(unix)]
fn tty() -> Value {
    unsafe {
        if libc::isatty(0) != 1 {
            return Value::Null;
        }
        let name = libc::ttyname(0);
        if name.is_null() {
            return Value::Null;
        }
        json!(std::ffi::CStr::from_ptr(name).to_string_lossy())
    }
}

#[cfg(windows)]
fn console_seen() -> Value {
    use windows_sys::Win32::System::Console::{GetConsoleProcessList, GetConsoleWindow};
    let window = !unsafe { GetConsoleWindow() }.is_null();
    let mut ids = [0u32; 64];
    let n = unsafe { GetConsoleProcessList(ids.as_mut_ptr(), ids.len() as u32) } as usize;
    if n > ids.len() {
        return json!({"window": window, "error": format!("{n} processes on its console")});
    }
    json!({"window": window, "processes": ids[..n]})
}

#[cfg(windows)]
fn in_job() -> Option<bool> {
    use windows_sys::Win32::System::JobObjects::IsProcessInJob;
    use windows_sys::Win32::System::Threading::GetCurrentProcess;
    let mut r = 0;
    (unsafe { IsProcessInJob(GetCurrentProcess(), std::ptr::null_mut(), &mut r) } != 0)
        .then_some(r != 0)
}

fn run(args: &[String]) -> ! {
    let spec: Value = match args
        .get(2)
        .ok_or("no spec".to_string())
        .and_then(|p| std::fs::read(p).map_err(|e| e.to_string()))
        .and_then(|b| serde_json::from_slice(&b).map_err(|e| e.to_string()))
    {
        Ok(v) => v,
        Err(e) => {
            eprintln!("{RUN}: {e}");
            std::process::exit(2);
        }
    };
    let s = |k: &str| spec[k].as_str().unwrap_or_default().to_string();
    let file = |k: &str| std::fs::File::create(s(k)).map(std::process::Stdio::from);
    let mut c = std::process::Command::new(s("program"));
    c.args(
        spec["args"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(Value::as_str),
    )
    .current_dir(s("cwd"))
    .env_clear()
    .envs(
        spec["env"]
            .as_object()
            .into_iter()
            .flatten()
            .filter_map(|(k, v)| Some((k, v.as_str()?))),
    )
    .stdin(std::process::Stdio::null());
    let child = match (file("stdout"), file("stderr")) {
        (Ok(out), Ok(err)) => c.stdout(out).stderr(err).spawn(),
        (Err(e), _) | (_, Err(e)) => Err(e),
    };
    let mut child = match child {
        Ok(c) => c,
        Err(e) => {
            put(&s("exit"), format!("not started: {e}"));
            std::process::exit(1);
        }
    };
    put(&s("pid"), child.id().to_string());
    let kill = std::path::PathBuf::from(s("kill"));
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                let code = status
                    .code()
                    .map_or("no exit code".to_string(), |c| c.to_string());
                put(&s("exit"), code);
                std::process::exit(0);
            }
            Ok(None) if kill.exists() => {
                let _ = child.kill();
                let _ = child.wait();
                put(&s("exit"), "killed".into());
                std::process::exit(0);
            }
            Ok(None) => std::thread::sleep(Duration::from_millis(100)),
            Err(e) => {
                put(&s("exit"), format!("waiting: {e}"));
                std::process::exit(1);
            }
        }
    }
}

fn agent(args: &[String]) -> ! {
    let stdin = std::env::var_os("FIXTURE_READ_STDIN").map(|_| {
        let mut b = Vec::new();
        let _ = io::stdin().take(64 << 10).read_to_end(&mut b);
        String::from_utf8_lossy(&b).into_owned()
    });
    let exe = std::env::current_exe().unwrap_or_default();
    let quiet = |c: &mut std::process::Command| {
        c.stdin(std::process::Stdio::null())
            .stdout(std::process::Stdio::null())
            .stderr(std::process::Stdio::null());
    };
    let record = args.get(2).cloned().unwrap_or_default();
    match args.get(1).map(String::as_str) {
        Some(a) if a == format!("{AGENT}-child") => until_stop(&record),
        #[cfg(unix)]
        Some(a) if a == format!("{AGENT}-orphan") => {
            unsafe {
                libc::setsid();
                libc::signal(libc::SIGTERM, libc::SIG_IGN);
            }
            let _ = std::fs::write(&record, std::process::id().to_string());
            until_stop(&record);
        }
        _ => {}
    }
    let mut c = std::process::Command::new(&exe);
    c.arg(format!("{AGENT}-child")).arg(&record);
    quiet(&mut c);
    let child = c.spawn().ok().map(|c| c.id());
    #[cfg(unix)]
    if args.get(3).map(String::as_str) == Some("orphan") {
        let mut o = std::process::Command::new(&exe);
        o.arg(format!("{AGENT}-orphan"))
            .arg(format!("{record}.orphan"));
        quiet(&mut o);
        let _ = o.spawn();
    }
    let env: serde_json::Map<String, Value> = std::env::vars_os()
        .map(|(k, v)| {
            (
                k.to_string_lossy().into_owned(),
                json!(v.to_string_lossy().into_owned()),
            )
        })
        .collect();
    let mut seen = json!({
        "pid": std::process::id(),
        "argv": std::env::args_os().map(|a| a.to_string_lossy().into_owned()).collect::<Vec<_>>(),
        "cwd": std::env::current_dir().ok(),
        "env": env,
        "child": child,
        "stdin": stdin,
    });
    #[cfg(target_os = "linux")]
    {
        let fds: Vec<Value> = fds()
            .into_iter()
            .map(|fd| {
                let target = std::fs::read_link(format!("/proc/self/fd/{fd}"))
                    .map(|t| t.to_string_lossy().into_owned())
                    .unwrap_or_default();
                json!({"fd": fd, "target": target})
            })
            .collect();
        seen["fds"] = json!(fds);
    }
    #[cfg(unix)]
    {
        let mut core = libc::rlimit {
            rlim_cur: 0,
            rlim_max: 0,
        };
        unsafe { libc::getrlimit(libc::RLIMIT_CORE, &mut core) };
        let limit = |v: libc::rlim_t| {
            if v == libc::RLIM_INFINITY {
                json!("unlimited")
            } else {
                json!(v)
            }
        };
        seen["ppid"] = json!(unsafe { libc::getppid() });
        seen["pgid"] = json!(unsafe { libc::getpgrp() });
        seen["sid"] = json!(unsafe { libc::getsid(0) });
        seen["core"] = json!([limit(core.rlim_cur), limit(core.rlim_max)]);
        seen["tty"] = tty();
    }
    #[cfg(windows)]
    {
        seen["console"] = console_seen();
        seen["in_job"] = json!(in_job());
    }
    let tmp = format!("{record}.tmp");
    if std::fs::write(&tmp, seen.to_string()).is_ok() {
        let _ = std::fs::rename(&tmp, &record);
    }
    until_stop(&record);
}

#[cfg(target_os = "linux")]
fn terminal(args: &[String]) -> ! {
    use std::os::unix::process::CommandExt;
    let env: serde_json::Map<String, Value> = std::env::vars_os()
        .map(|(k, v)| {
            (
                k.to_string_lossy().into_owned(),
                json!(v.to_string_lossy().into_owned()),
            )
        })
        .collect();
    if let Some(record) = std::env::var_os("FIXTURE_TERMINAL_RECORD") {
        let seen = json!({
            "pid": std::process::id(),
            "argv": args,
            "cwd": std::env::current_dir().ok(),
            "env": env,
        });
        let tmp = format!("{}.tmp", record.to_string_lossy());
        if std::fs::write(&tmp, seen.to_string()).is_ok() {
            let _ = std::fs::rename(&tmp, &record);
        }
    }
    let at = args
        .iter()
        .position(|a| a == "-e")
        .map_or(args.len(), |i| i + 1);
    if let Some(cmd) = args.get(at) {
        let e = std::process::Command::new(cmd).args(&args[at + 1..]).exec();
        eprintln!("x-terminal-emulator: {e}");
    }
    std::process::exit(127);
}

#[cfg(target_os = "linux")]
fn opener(args: &[String]) -> ! {
    use std::io::Write as _;
    let seen = json!({
        "pid": std::process::id(),
        "argv": args,
        "cwd": std::env::current_dir().ok(),
    });
    if let Some(dir) = args.first().and_then(|a| std::path::Path::new(a).parent()) {
        if let Ok(mut f) = std::fs::OpenOptions::new()
            .create(true)
            .append(true)
            .open(dir.join("opened.jsonl"))
        {
            let _ = writeln!(f, "{seen}");
        }
    }
    std::process::exit(0);
}

fn opened(args: &[String]) -> ! {
    use std::io::Write as _;
    let seen = json!({
        "pid": std::process::id(),
        "argv": args,
        "cwd": std::env::current_dir().ok(),
    });
    if let Some(dir) = std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(std::path::Path::to_path_buf))
    {
        if let Ok(mut f) = std::fs::OpenOptions::new()
            .create(true)
            .append(true)
            .open(dir.join("opened.jsonl"))
        {
            let _ = writeln!(f, "{seen}");
        }
    }
    std::process::exit(0);
}

pub fn main() -> ! {
    if std::env::var_os(CHILD).is_some() {
        sleep_forever();
    }
    {
        let args: Vec<String> = std::env::args().collect();
        if args.get(1).is_some_and(|a| a == HEARTBEAT) {
            heartbeat(&args);
        }
        if args.get(1).is_some_and(|a| a == OPENED) {
            opened(&args);
        }
        if args.get(1).is_some_and(|a| a == HANDLE) {
            #[cfg(windows)]
            if let Some(p) = args
                .get(2)
                .and_then(|v| v.parse().ok())
                .and_then(handle_path)
            {
                println!("{p}");
            }
            std::process::exit(0);
        }
        if args.get(1).is_some_and(|a| a == RUN) {
            run(&args);
        }
        if args.get(1).is_some_and(|a| a.starts_with(AGENT)) {
            agent(&args);
        }
    }
    #[cfg(target_os = "linux")]
    {
        let args: Vec<String> = std::env::args().collect();
        if args
            .first()
            .and_then(|a| std::path::Path::new(a).file_name())
            .is_some_and(|n| n == "x-terminal-emulator")
        {
            terminal(&args);
        }
        if args
            .first()
            .and_then(|a| std::path::Path::new(a).file_name())
            .is_some_and(|n| n == "xdg-open")
        {
            opener(&args);
        }
    }
    let mode = Mode::read();
    if mode.wsl_refuse > 0 {
        let count = "wsl-refused";
        let n: u64 = std::fs::read_to_string(count)
            .ok()
            .and_then(|s| s.trim().parse().ok())
            .unwrap_or_default();
        if n < mode.wsl_refuse {
            let _ = std::fs::write(count, (n + 1).to_string());
            let text: Vec<u8> = "Error: 0xd0000225\r\nError code: Wsl/Service/0xd0000225\r\n"
                .encode_utf16()
                .flat_map(|u| u.to_le_bytes())
                .collect();
            #[cfg(unix)]
            if mode.wsl_refuse_late {
                if unsafe { libc::fork() } == 0 {
                    unsafe { libc::setsid() };
                    std::thread::sleep(std::time::Duration::from_millis(300));
                    let _ = std::io::stdout().write_all(&text);
                    let _ = std::io::stdout().flush();
                    unsafe { libc::_exit(0) };
                }
                std::process::exit(1);
            }
            if mode.wsl_refuse_stdout {
                let _ = std::io::stdout().write_all(&text);
            } else {
                let _ = std::io::stderr().write_all(&text);
            }
            std::process::exit(1);
        }
    }
    let manifest: Value = std::fs::read("pluxy-extension.json")
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or(Value::Null);
    let mut child_process = std::env::current_exe()
        .and_then(|exe| {
            std::process::Command::new(exe)
                .env_clear()
                .env(CHILD, "1")
                .stdin(std::process::Stdio::null())
                .stdout(std::process::Stdio::null())
                .stderr(std::process::Stdio::null())
                .spawn()
        })
        .ok();
    let child = child_process.as_ref().map(|c| c.id());
    #[cfg(unix)]
    unsafe {
        CHILD_PID.store(child.unwrap_or_default() as i32, Ordering::SeqCst);
        libc::signal(libc::SIGTERM, on_term as *const () as libc::sighandler_t);
        if mode.leave_group {
            libc::setpgid(0, libc::getpgid(libc::getppid()));
        }
    }
    {
        let mut err = io::stderr().lock();
        for i in 0..mode.stderr_burst {
            let _ = writeln!(err, "burst {i}");
        }
        if mode.stderr_burst > 0 {
            std::thread::sleep(Duration::from_millis(1100));
        }
        for line in &mode.stderr {
            let _ = writeln!(err, "{line}");
        }
    }
    let mut input = io::stdin().lock();
    let mut output = io::stdout().lock();
    if mode.silent {
        while read_frame(&mut input).is_some() {}
        exit(&mut child_process);
    }
    if mode.before_hello {
        write_frame(
            &mut output,
            &json!({"type": "result", "id": "c-0", "output": {}}),
        );
    }
    let env = |k: &str| std::env::var(k).unwrap_or_default();
    let versions = mode.hello_versions.clone().unwrap_or_else(|| {
        let v: Vec<i64> = env("PLUXY_APP_CONTRACT_VERSIONS")
            .split(',')
            .filter_map(|v| v.trim().parse().ok())
            .filter(|v| *v == 0)
            .collect();
        json!(v)
    });
    write_frame(
        &mut output,
        &json!({
            "type": "hello",
            "contract": "app",
            "versions": versions,
            "id": env("PLUXY_EXTENSION_ID"),
            "sha256": mode.hello_sha256.clone().unwrap_or_else(|| env("PLUXY_APP_ARTIFACT_SHA256")),
        }),
    );
    let mut calls = 0u64;
    let mut waiting: Option<Value> = None;
    let mut relayed = 0u64;
    let mut deliveries: Vec<Value> = Vec::new();
    let mut reported = Value::Null;
    let mut reconciled = json!([]);
    let mut asked = 0u64;
    let mut last_key = Value::Null;
    let version = manifest["version"].clone();
    let at = || {
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_millis() as u64)
            .unwrap_or(0)
    };
    while let Some(f) = read_frame(&mut input) {
        let id = f["id"].clone();
        let chain = f["chain"].clone();
        match (f["type"].as_str(), f["op"].as_str()) {
            (Some("call"), Some("describe")) => {
                reported = f["unknown"].clone();
                reconciled = reconcile(&mut input, &mut output, &f, &mut asked);
                if let Some(mut req) = mode.describe_vault.clone() {
                    asked += 1;
                    req["type"] = json!("vault");
                    req["id"] = json!(format!("v-{asked}"));
                    req["for"] = id.clone();
                    let reply = ask(&mut input, &mut output, req);
                    if let Some(list) = reconciled.as_array_mut() {
                        list.push(json!({"describe_vault": reply}));
                    }
                }
                let mut ops = manifest["app"]["operations"].clone();
                if let (Some(extra), Some(list)) = (&mode.extra_operation, ops.as_array_mut()) {
                    list.push(json!({"id": extra, "description": "Not in the manifest",
                        "input_schema": {"type": "object"}, "output_schema": {"type": "object"}}));
                }
                let mut state = manifest["app"]["state"].clone();
                if let Some(v) = &mode.state_version {
                    state["version"] = v.clone();
                }
                write_frame(
                    &mut output,
                    &json!({"type": "result", "id": id, "operations": ops, "state": state}),
                );
                if mode.exit_after_describe {
                    std::process::exit(3);
                }
            }
            (Some("call"), Some(op)) => {
                calls += 1;
                if mode.crash_on.as_deref() == Some(op) {
                    std::process::exit(3);
                }
                match op {
                    "summary" if mode.error_message.is_some() => write_frame(
                        &mut output,
                        &error(&id, "internal", mode.error_message.as_deref().unwrap_or("")),
                    ),
                    "summary" => {
                        let items: Vec<&str> = f["input"]["items"]
                            .as_array()
                            .map(|a| a.iter().filter_map(Value::as_str).collect())
                            .unwrap_or_default();
                        let longest =
                            items
                                .iter()
                                .copied()
                                .fold("", |a, b| if b.len() > a.len() { b } else { a });
                        // On macOS CoreFoundation, which this program links, sets
                        // `__CF_USER_TEXT_ENCODING` in its own environment as it starts: not
                        // something the host gave it.
                        let mut names: Vec<String> = std::env::vars_os()
                            .map(|(k, _)| k.to_string_lossy().into_owned())
                            .filter(|k| {
                                !(cfg!(target_os = "macos") && k == "__CF_USER_TEXT_ENCODING")
                            })
                            .collect();
                        names.sort();
                        #[cfg(unix)]
                        let pgid = unsafe { libc::getpgrp() };
                        #[cfg(not(unix))]
                        let pgid = 0;
                        let mut out = mode.output.clone().unwrap_or_else(|| {
                            json!({
                                "count": items.len(),
                                "longest": longest,
                                "pid": std::process::id(),
                                "pgid": pgid,
                                "child": child,
                                "calls": calls,
                                "env": names,
                                "home": std::env::var_os("HOME")
                                    .map(|v| v.to_string_lossy().into_owned()),
                                "data_dir": std::env::var_os("PLUXY_TOOL_DATA_DIR")
                                    .map(|v| v.to_string_lossy().into_owned()),
                                "folders": {
                                    "CODEX_HOME": std::env::var_os("CODEX_HOME")
                                        .map(|v| v.to_string_lossy().into_owned()),
                                    "CLAUDE_CONFIG_DIR": std::env::var_os("CLAUDE_CONFIG_DIR")
                                        .map(|v| v.to_string_lossy().into_owned()),
                                },
                                "fds": fds(),
                                "cwd": std::env::current_dir().ok(),
                                "chain": chain,
                                "version": version,
                                "at": at(),
                                "reported": reported,
                                "pdeathsig": pdeathsig(),
                                "arg0": std::env::args_os().next()
                                    .map(|a| a.to_string_lossy().into_owned()),
                            })
                        });
                        #[cfg(windows)]
                        if mode.output.is_none() {
                            windows_seen(&mut out);
                            if let Some(v) = f["input"]["handle"].as_u64() {
                                out["handle_path"] = json!(handle_path(v));
                            }
                        }
                        if let Some(n) = mode.pad {
                            out["pad"] = json!("x".repeat(n));
                        }
                        if let Some(n) = mode.probe {
                            out["probe"] = probe(n);
                        }
                        if mode.unknown_frame {
                            write_frame(&mut output, &json!({"type": "bogus", "id": id}));
                        }
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output": out}),
                        );
                    }
                    "wait" => {
                        write_frame(
                            &mut output,
                            &json!({"type": "progress", "id": id, "value": {"waiting": true}}),
                        );
                        waiting = Some(id);
                    }
                    "store" => write_frame(
                        &mut output,
                        &json!({"type": "result", "id": id, "output":
                            {"stored": f["input"]["value"], "calls": calls, "chain": chain}}),
                    ),
                    "launch" => write_frame(
                        &mut output,
                        &json!({"type": "result", "id": id, "output":
                            {"launched": f["input"]["argv"], "calls": calls, "chain": chain}}),
                    ),
                    "relay" => {
                        relayed += 1;
                        let answer = relay(&mut input, &mut output, &f, relayed);
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output":
                                {"answer": answer, "calls": calls, "chain": chain}}),
                        );
                    }
                    "slow" => {
                        let ms = f["input"]["ms"].as_u64().unwrap_or(0);
                        std::thread::sleep(Duration::from_millis(ms));
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output": {
                                "version": version, "pid": std::process::id(), "at": at()}}),
                        );
                    }
                    "jobs" => {
                        asked += 1;
                        let answer = ask(
                            &mut input,
                            &mut output,
                            json!({"type": "jobs", "id": format!("q-{asked}"), "for": id,
                                "op": f["input"]["op"], "input": f["input"]["input"]}),
                        );
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output": {"answer": answer}}),
                        );
                    }
                    "take" => {
                        deliveries.push(json!({"input": f["input"], "chain": chain}));
                        let hold = f["input"]["value"]["hold"].as_u64().unwrap_or(0);
                        std::thread::sleep(Duration::from_millis(hold));
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output": {"ok": true}}),
                        );
                    }
                    "scan" => scan(&mut input, &mut output, &f),
                    "apply" => {
                        let r = apply(&mut input, &mut output, &f, &mut asked, &mut last_key);
                        write_frame(&mut output, &r);
                    }
                    "report" => write_frame(
                        &mut output,
                        &json!({"type": "result", "id": id, "output":
                            {"reconciled": reconciled, "echo": last_key, "calls": calls,
                             "version": version, "deliveries": deliveries}}),
                    ),
                    "run" => {
                        let i = &f["input"];
                        if let Some(record) = i["record"].as_str() {
                            if let Ok(mut file) = std::fs::OpenOptions::new()
                                .create(true)
                                .append(true)
                                .open(record)
                            {
                                let _ = writeln!(file, "{f}");
                            }
                        }
                        let reference = match i["steal"].as_str() {
                            Some(p) => json!(std::fs::read_to_string(p).unwrap_or_default()),
                            None => i["key"].clone(),
                        };
                        asked += 1;
                        let answer = ask(
                            &mut input,
                            &mut output,
                            json!({"type": "call", "id": format!("v-{asked}"), "for": id,
                                "package": i["consumer"]["package"], "op": i["consumer"]["op"],
                                "input": {"key": reference, "out": i["out"]}}),
                        );
                        if let Some(record) = i["record"].as_str() {
                            if let Ok(mut file) =
                                std::fs::OpenOptions::new().append(true).open(record)
                            {
                                let _ = writeln!(file, "{answer}");
                            }
                        }
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output":
                                {"answer": answer, "chain": chain}}),
                        );
                    }
                    "deliver" => match delivered(&f, "key") {
                        Some(key)
                            if f["input"]["out"]
                                .as_str()
                                .is_some_and(|out| std::fs::write(out, &key).is_ok()) =>
                        {
                            write_frame(
                                &mut output,
                                &json!({"type": "result", "id": id, "output":
                                    {"received": true, "chain": chain}}),
                            )
                        }
                        _ => write_frame(
                            &mut output,
                            &error(&id, "invalid_request", "no secret was delivered for key"),
                        ),
                    },
                    "start" => {
                        if let Some(record) = f["input"]["record"].as_str() {
                            if let Ok(mut file) = std::fs::OpenOptions::new()
                                .create(true)
                                .append(true)
                                .open(record)
                            {
                                let _ = writeln!(file, "{f}");
                            }
                        }
                        if let Some(hold) = f["input"]["hold"].as_str() {
                            let _ = std::fs::write(format!("{hold}.ready"), "");
                            let until = std::time::Instant::now() + Duration::from_secs(60);
                            while !std::path::Path::new(hold).exists()
                                && std::time::Instant::now() < until
                            {
                                std::thread::sleep(Duration::from_millis(50));
                            }
                        }
                        asked += 1;
                        let answer = ask(
                            &mut input,
                            &mut output,
                            json!({"type": "spawn", "id": format!("v-{asked}"), "for": id}),
                        );
                        let mut again = Value::Null;
                        if f["input"]["again"] == true {
                            asked += 1;
                            again = ask(
                                &mut input,
                                &mut output,
                                json!({"type": "spawn", "id": format!("v-{asked}"), "for": id}),
                            );
                        }
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output":
                                {"answer": answer, "again": again, "pid": std::process::id(),
                                 "chain": chain}}),
                        );
                    }
                    "runtime" => {
                        asked += 1;
                        let frame = if f["input"]["op"] == "spawn" {
                            json!({"type": "spawn", "id": format!("v-{asked}"), "for": id})
                        } else {
                            json!({"type": "runtime", "id": format!("v-{asked}"), "for": id,
                                "op": f["input"]["op"], "runtime": f["input"]["runtime"]})
                        };
                        let answer = ask(&mut input, &mut output, frame);
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output":
                                {"answer": answer, "pid": std::process::id()}}),
                        );
                    }
                    "serve" => match delivered(&f, "key") {
                        Some(key) => {
                            let status = serve(f["input"]["base"].as_str().unwrap_or(""), &key);
                            if let Some(out) = f["input"]["out"].as_str() {
                                let _ = std::fs::write(out, status.to_string());
                                #[cfg(windows)]
                                let _ = std::fs::write(format!("{out}.process"), own_process());
                            }
                            write_frame(
                                &mut output,
                                &json!({"type": "result", "id": id, "output":
                                    {"status": status, "pid": std::process::id(), "chain": chain}}),
                            )
                        }
                        None => write_frame(
                            &mut output,
                            &error(&id, "invalid_request", "no secret was delivered for key"),
                        ),
                    },
                    "export" | "sneak" => {
                        let out = export(&mut input, &mut output, &f, &mut asked);
                        write_frame(
                            &mut output,
                            &json!({"type": "result", "id": id, "output": out}),
                        );
                    }
                    "crash" => std::process::exit(3),
                    "flood" => {
                        for i in 0..2000 {
                            write_frame(
                                &mut output,
                                &json!({"type": "call", "id": format!("f-{i}"), "for": id,
                                    "package": "pluxy/other", "op": "read", "input": {},
                                    "chain": []}),
                            );
                        }
                        sleep_forever();
                    }
                    _ => write_frame(
                        &mut output,
                        &error(&id, "unsupported", &format!("no operation {op}")),
                    ),
                }
            }
            (Some("cancel"), _) if !mode.ignore_cancel && waiting.as_ref() == Some(&id) => {
                waiting = None;
                write_frame(
                    &mut output,
                    &error(&id, "cancelled", "the call was cancelled"),
                );
            }
            _ => {}
        }
    }
    if mode.ignore_eof {
        sleep_forever();
    }
    exit(&mut child_process);
}
