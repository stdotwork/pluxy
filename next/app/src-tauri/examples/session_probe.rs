#[cfg(not(target_os = "linux"))]
fn main() {
    eprintln!("session_probe runs on Linux only");
    std::process::exit(2);
}

#[cfg(target_os = "linux")]
fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    let result = match args.as_slice() {
        ["documents", file] => linux::documents(file),
        ["documents-delete", doc] => linux::documents_delete(doc),
        ["watcher"] => linux::watcher(),
        ["tray-pid", pid] => linux::tray_pid(pid),
        ["portal"] => linux::portal(),
        ["owner", name] => linux::owner(name),
        ["tray", pid, action] => linux::tray(pid, action),
        ["sni", pid] => linux::sni(pid),
        ["settings-portal", scheme] => linux::settings_portal(scheme),
        ["adopt-core", cores, program] => adopt_core(cores, program),
        ["install-core", cores, source, version] => install_core(cores, source, version),
        #[cfg(debug_assertions)]
        ["trust-marker", home] => pluxy_app::trust::write_test_marker(std::path::Path::new(home))
            .map(|nonce| vec![format!("nonce={nonce}")]),
        _ => Err(
            "usage: session_probe documents <file> | documents-delete <doc> | watcher | portal | owner <name> | tray <pid> <action> | sni <pid> | settings-portal <dark|light|none> | trust-marker <home> | adopt-core <cores> <program> | install-core <cores> <source> <version>"
                .into(),
        ),
    };
    match result {
        Ok(lines) => lines.iter().for_each(|line| println!("{line}")),
        Err(problem) => {
            eprintln!("{problem}");
            std::process::exit(1);
        }
    }
}

#[cfg(target_os = "linux")]
fn adopt_core(cores: &str, program: &str) -> Result<Vec<String>, String> {
    use pluxy_app::cores::Store;
    let store = Store::open(std::path::Path::new(cores))?;
    let path = std::path::Path::new(program);
    let (sha256, size) = Store::inspect(path)?;
    let (id, _) = store.adopt(path, &sha256, size)?;
    let mut state = store.state()?;
    state.selected = Some(id.clone());
    store.save_state(&state)?;
    Ok(vec![format!("id={id}")])
}

#[cfg(target_os = "linux")]
fn install_core(cores: &str, source: &str, version: &str) -> Result<Vec<String>, String> {
    use pluxy_app::cores::Store;
    let home = std::env::var_os("HOME").ok_or("install-core needs HOME")?;
    let trust = pluxy_app::trust::TrustStore::load(std::path::Path::new(&home))?;
    let store = Store::open(std::path::Path::new(cores))?;
    let id = store.install(store.stage(&trust, source, version)?)?;
    let mut state = store.state()?;
    state.selected = Some(id.clone());
    store.save_state(&state)?;
    Ok(vec![format!("id={id}")])
}

#[cfg(target_os = "linux")]
mod linux {
    use std::collections::HashMap;
    use std::fs::OpenOptions;
    use std::os::unix::fs::OpenOptionsExt;
    use std::path::Path;
    use std::sync::atomic::{AtomicU32, AtomicUsize, Ordering};
    use std::sync::Arc;
    use std::time::{Duration, Instant};

    use gio::glib::variant::{Handle, ObjectPath};
    use gio::glib::{timeout_future, MainContext, MainLoop, Variant, VariantTy};
    use gio::prelude::{ToVariant, UnixFDListExtManual};
    use gio::{
        bus_get_sync, BusType, Cancellable, DBusCallFlags, DBusConnection, DBusMessage,
        DBusMessageType, DBusNodeInfo, DBusSendMessageFlags, UnixFDList,
    };

    type Lines = Result<Vec<String>, String>;

    const TIMEOUT_MS: i32 = 10_000;
    const DOCUMENTS: &str = "org.freedesktop.portal.Documents";
    const DESKTOP: &str = "org.freedesktop.portal.Desktop";
    const GTK_BACKEND: &str = "org.freedesktop.impl.portal.desktop.gtk";
    const WATCHER: &str = "org.kde.StatusNotifierWatcher";
    const ITEM: &str = "org.kde.StatusNotifierItem";
    const ITEM_PATH: &str = "/StatusNotifierItem";
    const DESKTOP_PATH: &str = "/org/freedesktop/portal/desktop";
    const SETTINGS: &str = "org.freedesktop.portal.Settings";
    const APPEARANCE: &str = "org.freedesktop.appearance";
    const COLOR_SCHEME: &str = "color-scheme";
    const OPAQUE: u8 = 128;
    const SAME_COLOR: u8 = 8;

    const SETTINGS_XML: &str = r#"<node><interface name="org.freedesktop.portal.Settings">
        <method name="ReadAll">
            <arg type="as" name="namespaces" direction="in"/>
            <arg type="a{sa{sv}}" name="value" direction="out"/>
        </method>
        <method name="Read">
            <arg type="s" name="namespace" direction="in"/>
            <arg type="s" name="key" direction="in"/>
            <arg type="v" name="value" direction="out"/>
        </method>
        <method name="ReadOne">
            <arg type="s" name="namespace" direction="in"/>
            <arg type="s" name="key" direction="in"/>
            <arg type="v" name="value" direction="out"/>
        </method>
        <signal name="SettingChanged">
            <arg type="s" name="namespace"/>
            <arg type="s" name="key"/>
            <arg type="v" name="value"/>
        </signal>
        <property name="version" type="u" access="read"/>
    </interface></node>"#;

    const ITEM_XML: &str = r#"<node><interface name="org.kde.StatusNotifierItem">
        <property name="Category" type="s" access="read"/>
        <property name="Id" type="s" access="read"/>
        <property name="Title" type="s" access="read"/>
        <property name="Status" type="s" access="read"/>
        <property name="IconName" type="s" access="read"/>
        <property name="Menu" type="o" access="read"/>
        <property name="ItemIsMenu" type="b" access="read"/>
    </interface></node>"#;

    fn session() -> Result<DBusConnection, String> {
        bus_get_sync(BusType::Session, Cancellable::NONE)
            .map_err(|e| format!("cannot reach the session bus: {}", e.message()))
    }

    fn reply_type(signature: &str) -> &VariantTy {
        VariantTy::new(signature).expect("a valid reply signature")
    }

    fn call(
        conn: &DBusConnection,
        name: &str,
        path: &str,
        interface: &str,
        method: &str,
        params: Option<&Variant>,
        reply: &str,
    ) -> Result<Variant, String> {
        conn.call_sync(
            Some(name),
            path,
            interface,
            method,
            params,
            Some(reply_type(reply)),
            DBusCallFlags::NONE,
            TIMEOUT_MS,
            Cancellable::NONE,
        )
        .map_err(|e| format!("{name} {interface}.{method}: {}", e.message()))
    }

    fn bus_call(
        conn: &DBusConnection,
        method: &str,
        params: &Variant,
        reply: &str,
    ) -> Result<Variant, String> {
        call(
            conn,
            "org.freedesktop.DBus",
            "/org/freedesktop/DBus",
            "org.freedesktop.DBus",
            method,
            Some(params),
            reply,
        )
    }

    fn name_owner(conn: &DBusConnection, name: &str) -> Result<String, String> {
        let (owner,) = bus_call(conn, "GetNameOwner", &(name,).to_variant(), "(s)")?
            .get::<(String,)>()
            .ok_or("GetNameOwner answered with something else than a name")?;
        Ok(owner)
    }

    fn owner_pid(conn: &DBusConnection, name: &str) -> Result<u32, String> {
        let (pid,) = bus_call(
            conn,
            "GetConnectionUnixProcessID",
            &(name,).to_variant(),
            "(u)",
        )?
        .get::<(u32,)>()
        .ok_or("GetConnectionUnixProcessID answered with something else than a pid")?;
        Ok(pid)
    }

    pub fn owner(name: &str) -> Lines {
        let conn = session()?;
        Ok(vec![format!("pid={}", owner_pid(&conn, name)?)])
    }

    pub fn documents(file: &str) -> Lines {
        let conn = session()?;
        let path = "/org/freedesktop/portal/documents";
        let (mount,) = call(
            &conn,
            DOCUMENTS,
            path,
            DOCUMENTS,
            "GetMountPoint",
            None,
            "(ay)",
        )?
        .get::<(Vec<u8>,)>()
        .ok_or("GetMountPoint answered with something else than a path")?;
        let mount = String::from_utf8(mount.into_iter().take_while(|b| *b != 0).collect())
            .map_err(|_| "the document portal's mount point is not UTF-8")?;

        // The portal wants an O_PATH descriptor.
        let handle = OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_PATH)
            .open(file)
            .map_err(|e| format!("cannot open {file}: {e}"))?;
        let fds = UnixFDList::new();
        fds.append(handle)
            .map_err(|e| format!("cannot pass the file descriptor: {}", e.message()))?;
        // The message API, because gio-rs's call_with_unix_fd_list_sync panics on a reply that
        // carries no descriptors.
        let message = DBusMessage::new_method_call(Some(DOCUMENTS), path, Some(DOCUMENTS), "Add");
        message.set_body(&(Handle(0), false, false).to_variant());
        message.set_unix_fd_list(Some(&fds));
        let (reply, _) = conn
            .send_message_with_reply_sync(
                &message,
                DBusSendMessageFlags::NONE,
                TIMEOUT_MS,
                Cancellable::NONE,
            )
            .map_err(|e| format!("{DOCUMENTS}.Add: {}", e.message()))?;
        // Not to_gerror, which gio-rs asserts wrongly.
        if reply.message_type() == DBusMessageType::Error {
            let name = reply
                .error_name()
                .map(|n| n.to_string())
                .unwrap_or_default();
            let text = reply
                .body()
                .and_then(|body| body.get::<(String,)>())
                .map(|(t,)| t)
                .unwrap_or_default();
            return Err(format!("{DOCUMENTS}.Add: {name}: {text}"));
        }
        let (doc,) = reply
            .body()
            .and_then(|body| body.get::<(String,)>())
            .ok_or("Add answered with something else than a document id")?;
        let name = Path::new(file)
            .file_name()
            .and_then(|n| n.to_str())
            .ok_or("the file has no name")?;
        Ok(vec![
            format!("mount={mount}"),
            format!("doc={doc}"),
            format!("name={name}"),
        ])
    }

    pub fn documents_delete(doc: &str) -> Lines {
        let conn = session()?;
        call(
            &conn,
            DOCUMENTS,
            "/org/freedesktop/portal/documents",
            DOCUMENTS,
            "Delete",
            Some(&(doc,).to_variant()),
            "()",
        )?;
        Ok(vec![format!("deleted={doc}")])
    }

    pub fn portal() -> Lines {
        let conn = session()?;
        let backend = owner_pid(&conn, GTK_BACKEND)
            .map_err(|e| format!("the gtk portal backend is not running: {e}"))?;
        let (xml,) = call(
            &conn,
            DESKTOP,
            "/org/freedesktop/portal/desktop",
            "org.freedesktop.DBus.Introspectable",
            "Introspect",
            None,
            "(s)",
        )?
        .get::<(String,)>()
        .ok_or("Introspect answered with something else than XML")?;
        let node = DBusNodeInfo::for_xml(&xml)
            .map_err(|e| format!("the portal frontend's description: {}", e.message()))?;
        for interface in [
            "org.freedesktop.portal.FileChooser",
            "org.freedesktop.portal.Settings",
        ] {
            if node.lookup_interface(interface).is_none() {
                return Err(format!("the portal frontend does not offer {interface}"));
            }
        }
        call(
            &conn,
            DESKTOP,
            "/org/freedesktop/portal/desktop",
            "org.freedesktop.portal.Settings",
            "ReadAll",
            Some(&(vec!["org.freedesktop.appearance"],).to_variant()),
            "(a{sa{sv}})",
        )?;
        Ok(vec![
            format!("frontend_pid={}", owner_pid(&conn, DESKTOP)?),
            format!("gtk_backend_pid={backend}"),
        ])
    }

    struct Row {
        id: i32,
        label: String,
        enabled: bool,
    }

    struct Item {
        name: String,
        path: String,
    }

    fn app_tray(conn: &DBusConnection, pid: &str) -> Result<Item, String> {
        let pid: u32 = pid.parse().map_err(|_| "invalid app pid")?;
        let item = MainContext::default().block_on(app_item(conn, pid))?;
        Ok(match item.find('/') {
            Some(at) => Item {
                name: item[..at].to_string(),
                path: item[at..].to_string(),
            },
            None => Item {
                name: item,
                path: ITEM_PATH.to_string(),
            },
        })
    }

    fn menu_path(conn: &DBusConnection, item: &Item) -> Result<String, String> {
        let (menu,) = call(
            conn,
            &item.name,
            &item.path,
            "org.freedesktop.DBus.Properties",
            "Get",
            Some(&(ITEM, "Menu").to_variant()),
            "(v)",
        )?
        .get::<(Variant,)>()
        .ok_or("Menu is not a variant")?;
        Ok(menu
            .get::<ObjectPath>()
            .ok_or("Menu is not an object path")?
            .as_str()
            .to_string())
    }

    fn menu_rows(conn: &DBusConnection, item: &Item, menu: &str) -> Result<Vec<Row>, String> {
        let layout = call(
            conn,
            &item.name,
            menu,
            "com.canonical.dbusmenu",
            "GetLayout",
            Some(&(0i32, -1i32, Vec::<String>::new()).to_variant()),
            "(u(ia{sv}av))",
        )?;
        fn walk(node: Variant, rows: &mut Vec<Row>) -> Result<(), String> {
            let (id, props, children) = node
                .get::<(i32, HashMap<String, Variant>, Vec<Variant>)>()
                .ok_or("invalid dbusmenu layout")?;
            let label = props
                .get("label")
                .and_then(|v| v.get::<String>())
                .unwrap_or_default();
            let enabled = props
                .get("enabled")
                .and_then(|v| v.get::<bool>())
                .unwrap_or(true);
            rows.push(Row { id, label, enabled });
            for child in children {
                walk(child, rows)?;
            }
            Ok(())
        }
        let mut rows = Vec::new();
        walk(layout.child_value(1), &mut rows)?;
        Ok(rows)
    }

    pub fn tray(pid: &str, action: &str) -> Lines {
        let conn = session()?;
        let item = app_tray(&conn, pid)?;
        let menu = menu_path(&conn, &item)?;
        let rows = menu_rows(&conn, &item, &menu)?;
        let mut out = vec![format!("item={}{}", item.name, item.path)];
        for row in &rows {
            if !row.label.is_empty() {
                out.push(format!("{}={}", row.label, row.enabled));
            }
        }
        if action != "inspect" {
            let row = rows.iter().find(|r| r.label == action).ok_or_else(|| {
                let labels: Vec<&str> = rows.iter().map(|r| r.label.as_str()).collect();
                format!("tray has no {action:?} item: {labels:?}")
            })?;
            call(
                &conn,
                &item.name,
                &menu,
                "com.canonical.dbusmenu",
                "Event",
                Some(&(row.id, "clicked", 0i32.to_variant(), 0u32).to_variant()),
                "()",
            )?;
            out.push(format!("clicked={action}"));
        }
        Ok(out)
    }

    fn without_mnemonic(label: &str) -> String {
        let mut plain = String::with_capacity(label.len());
        let mut chars = label.chars().peekable();
        while let Some(c) = chars.next() {
            if c != '_' {
                plain.push(c);
            } else if chars.peek() == Some(&'_') {
                chars.next();
                plain.push('_');
            }
        }
        plain
    }

    type Pixmap = (i32, i32, Vec<u8>);

    struct IconVerdict {
        width: i32,
        height: i32,
        opaque: usize,
        mean: [u8; 3],
        spread: u8,
    }

    fn icon_verdict((width, height, argb): &Pixmap) -> Result<IconVerdict, String> {
        let pixels = usize::try_from(i64::from(*width) * i64::from(*height))
            .map_err(|_| format!("the icon is {width}x{height}"))?;
        if pixels == 0 || argb.len() != pixels * 4 {
            return Err(format!(
                "the {width}x{height} icon carries {} bytes, not {}",
                argb.len(),
                pixels * 4
            ));
        }
        let opaque: Vec<[u8; 3]> = argb
            .as_chunks::<4>()
            .0
            .iter()
            .filter(|p| p[0] >= OPAQUE)
            .map(|p| [p[1], p[2], p[3]])
            .collect();
        if opaque.is_empty() {
            return Err(format!("the {width}x{height} icon has no opaque pixel"));
        }
        let mut mean = [0u8; 3];
        for (c, m) in mean.iter_mut().enumerate() {
            let sum: usize = opaque.iter().map(|p| usize::from(p[c])).sum();
            *m = ((sum + opaque.len() / 2) / opaque.len()) as u8;
        }
        let spread = opaque
            .iter()
            .flat_map(|p| (0..3).map(move |c| p[c].abs_diff(mean[c])))
            .max()
            .unwrap_or(0);
        Ok(IconVerdict {
            width: *width,
            height: *height,
            opaque: opaque.len(),
            mean,
            spread,
        })
    }

    pub fn sni(pid: &str) -> Lines {
        let conn = session()?;
        let item = app_tray(&conn, pid)?;
        let (props,) = call(
            &conn,
            &item.name,
            &item.path,
            "org.freedesktop.DBus.Properties",
            "GetAll",
            Some(&(ITEM,).to_variant()),
            "(a{sv})",
        )?
        .get::<(HashMap<String, Variant>,)>()
        .ok_or("GetAll answered with something else than properties")?;
        let prop = |name: &str| {
            props
                .get(name)
                .ok_or_else(|| format!("the item {}{} has no {name}", item.name, item.path))
        };
        let title = prop("Title")?
            .get::<String>()
            .ok_or("Title is not a string")?;
        let tooltip = prop("ToolTip")?;
        let (_, _, tip_title, description) = tooltip
            .get::<(String, Vec<Pixmap>, String, String)>()
            .ok_or_else(|| format!("ToolTip is a {}, not (sa(iiay)ss)", tooltip.type_()))?;
        let icons = prop("IconPixmap")?;
        let icons = icons
            .get::<Vec<Pixmap>>()
            .ok_or_else(|| format!("IconPixmap is a {}, not a(iiay)", icons.type_()))?;
        let largest = icons
            .iter()
            .max_by_key(|(w, h, _)| i64::from(*w) * i64::from(*h))
            .ok_or("IconPixmap holds no icon")?;
        let icon = icon_verdict(largest)?;
        let menu = menu_path(&conn, &item)?;
        let rows: Vec<serde_json::Value> = menu_rows(&conn, &item, &menu)?
            .iter()
            .filter(|r| !r.label.is_empty())
            .map(|r| serde_json::json!({"label": without_mnemonic(&r.label), "enabled": r.enabled}))
            .collect();
        let [r, g, b] = icon.mean;
        Ok(vec![
            format!("item={}{}", item.name, item.path),
            format!("title={}", serde_json::json!(title)),
            format!("tooltip_title={}", serde_json::json!(tip_title)),
            format!("tooltip={}", serde_json::json!(description)),
            format!("icons={}", icons.len()),
            format!("icon_size={}x{}", icon.width, icon.height),
            format!("icon_opaque={}", icon.opaque),
            format!("icon_mono={}", icon.spread <= SAME_COLOR),
            format!("icon_spread={}", icon.spread),
            format!("icon_rgb=#{r:02x}{g:02x}{b:02x}"),
            format!("menu={}", serde_json::Value::Array(rows)),
        ])
    }

    fn scheme_of(word: &str) -> Option<u32> {
        match word {
            "none" => Some(0),
            "dark" => Some(1),
            "light" => Some(2),
            _ => None,
        }
    }

    pub fn settings_portal(first: &str) -> Lines {
        let scheme =
            Arc::new(AtomicU32::new(scheme_of(first).ok_or_else(|| {
                format!("no colour scheme {first:?}: dark, light or none")
            })?));
        let conn = session()?;
        let node = DBusNodeInfo::for_xml(SETTINGS_XML).map_err(|e| e.message().to_string())?;
        let interface = node
            .lookup_interface(SETTINGS)
            .ok_or("the settings interface is missing")?;
        let served = Arc::clone(&scheme);
        conn.register_object(DESKTOP_PATH, &interface)
            .method_call(move |_, _, _, _, method, params, call| {
                let now = served.load(Ordering::SeqCst).to_variant();
                match method {
                    "ReadAll" => {
                        let wanted = params
                            .get::<(Vec<String>,)>()
                            .map(|(n,)| n)
                            .unwrap_or_default();
                        let mut all: HashMap<String, HashMap<String, Variant>> = HashMap::new();
                        if wanted.is_empty()
                            || wanted
                                .iter()
                                .any(|n| n == APPEARANCE || n == "org.freedesktop.*")
                        {
                            all.insert(
                                APPEARANCE.to_string(),
                                HashMap::from([(COLOR_SCHEME.to_string(), now)]),
                            );
                        }
                        call.return_value(Some(&(all,).to_variant()));
                    }
                    "Read" | "ReadOne" => match params.get::<(String, String)>() {
                        Some((namespace, key))
                            if namespace == APPEARANCE && key == COLOR_SCHEME =>
                        {
                            let value = if method == "Read" {
                                Variant::from_variant(&now)
                            } else {
                                now
                            };
                            call.return_value(Some(&(value,).to_variant()));
                        }
                        _ => call.return_dbus_error(
                            "org.freedesktop.portal.Error.NotFound",
                            "this test portal serves only org.freedesktop.appearance color-scheme",
                        ),
                    },
                    _ => call.return_dbus_error(
                        "org.freedesktop.DBus.Error.UnknownMethod",
                        &format!("this test portal has no {method}"),
                    ),
                }
            })
            .property(|_, _, _, _, _| 2u32.to_variant())
            .build()
            .map_err(|e| format!("cannot export {SETTINGS}: {}", e.message()))?;
        let (granted,) = bus_call(&conn, "RequestName", &(DESKTOP, 4u32).to_variant(), "(u)")?
            .get::<(u32,)>()
            .ok_or("RequestName answered with something else than a code")?;
        if granted != 1 {
            let holder = owner_pid(&conn, DESKTOP)
                .map(|p| format!("pid {p}"))
                .unwrap_or_else(|e| e);
            return Err(format!(
                "cannot own {DESKTOP} (code {granted}): {holder} has it"
            ));
        }
        println!("portal_pid={}", std::process::id());
        println!("scheme={}", scheme.load(Ordering::SeqCst));
        let changes = Arc::clone(&scheme);
        let signals = conn.clone();
        std::thread::spawn(move || {
            for line in std::io::stdin().lines() {
                let Ok(line) = line else { break };
                let Some(next) = scheme_of(line.trim()) else {
                    println!("error=no colour scheme {line:?}");
                    continue;
                };
                changes.store(next, Ordering::SeqCst);
                match signals.emit_signal(
                    None,
                    DESKTOP_PATH,
                    SETTINGS,
                    "SettingChanged",
                    Some(&(APPEARANCE, COLOR_SCHEME, next.to_variant()).to_variant()),
                ) {
                    Ok(()) => println!("scheme={next}"),
                    Err(e) => println!("error=SettingChanged: {}", e.message()),
                }
            }
            std::process::exit(0);
        });
        MainLoop::new(None, false).run();
        Ok(vec![])
    }

    async fn registered_items(conn: &DBusConnection) -> Result<Vec<String>, String> {
        let reply = conn
            .call_future(
                Some(WATCHER),
                "/StatusNotifierWatcher",
                "org.freedesktop.DBus.Properties",
                "Get",
                Some(&(WATCHER, "RegisteredStatusNotifierItems").to_variant()),
                Some(reply_type("(v)")),
                DBusCallFlags::NONE,
                TIMEOUT_MS,
            )
            .await
            .map_err(|e| format!("{WATCHER} RegisteredStatusNotifierItems: {}", e.message()))?;
        let (value,) = reply
            .get::<(Variant,)>()
            .ok_or("the item list is not a variant")?;
        value
            .get::<Vec<String>>()
            .ok_or_else(|| "RegisteredStatusNotifierItems is not a list of names".into())
    }

    pub fn tray_pid(pid: &str) -> Lines {
        let pid: u32 = pid.parse().map_err(|_| "invalid app pid")?;
        let conn = session()?;
        let item = MainContext::default().block_on(app_item(&conn, pid))?;
        Ok(vec![format!("app_tray_pid={pid}"), format!("item={item}")])
    }

    async fn app_item(conn: &DBusConnection, pid: u32) -> Result<String, String> {
        let deadline = Instant::now() + Duration::from_secs(10);
        loop {
            for item in registered_items(conn).await? {
                let name = item.split('/').next().unwrap_or("");
                if owner_pid(conn, name).ok() == Some(pid) {
                    return Ok(item);
                }
            }
            if Instant::now() >= deadline {
                return Err(format!("no registered tray item belongs to app pid {pid}"));
            }
            timeout_future(Duration::from_millis(100)).await;
        }
    }

    pub fn watcher() -> Lines {
        let conn = session()?;
        let owner =
            name_owner(&conn, WATCHER).map_err(|e| format!("{WATCHER} has no owner: {e}"))?;
        let watcher_pid = owner_pid(&conn, &owner)?;

        let reads = Arc::new(AtomicUsize::new(0));
        let node = DBusNodeInfo::for_xml(ITEM_XML).map_err(|e| e.message().to_string())?;
        let interface = node
            .lookup_interface(ITEM)
            .ok_or("the item interface is missing")?;
        let counted = Arc::clone(&reads);
        conn.register_object(ITEM_PATH, &interface)
            .method_call(|_, _, _, _, _, _, call| {
                call.return_dbus_error("org.freedesktop.DBus.Error.UnknownMethod", "no methods")
            })
            .property(move |_, _, _, _, property| {
                counted.fetch_add(1, Ordering::SeqCst);
                match property {
                    "Category" => "ApplicationStatus".to_variant(),
                    "Id" => "pluxy-native-test".to_variant(),
                    "Title" => "pluxy native test".to_variant(),
                    "Status" => "Active".to_variant(),
                    "IconName" => "application-x-executable".to_variant(),
                    "Menu" => ObjectPath::try_from("/NO_DBUSMENU")
                        .expect("an object path")
                        .to_variant(),
                    "ItemIsMenu" => false.to_variant(),
                    _ => ().to_variant(),
                }
            })
            .build()
            .map_err(|e| format!("cannot export the item: {}", e.message()))?;

        let name = format!("{ITEM}-{}-1", std::process::id());
        let (granted,) = bus_call(
            &conn,
            "RequestName",
            &(name.as_str(), 4u32).to_variant(),
            "(u)",
        )?
        .get::<(u32,)>()
        .ok_or("RequestName answered with something else than a code")?;
        if granted != 1 {
            return Err(format!("cannot own {name} (code {granted})"));
        }
        let entry = format!("{name}{ITEM_PATH}");

        // The watcher reads the item's properties after registering it, so the main context must
        // run while this waits.
        MainContext::default().block_on(async {
            conn.call_future(
                Some(WATCHER),
                "/StatusNotifierWatcher",
                WATCHER,
                "RegisterStatusNotifierItem",
                Some(&(name.as_str(),).to_variant()),
                Some(VariantTy::UNIT),
                DBusCallFlags::NONE,
                TIMEOUT_MS,
            )
            .await
            .map_err(|e| format!("{WATCHER}.RegisterStatusNotifierItem: {}", e.message()))?;

            let deadline = Instant::now() + Duration::from_secs(10);
            loop {
                let items = registered_items(&conn).await?;
                if items.contains(&entry) && reads.load(Ordering::SeqCst) > 0 {
                    break;
                }
                if Instant::now() > deadline {
                    return Err(format!(
                        "registered {entry}, but the watcher lists {items:?} and read the item's properties {} times",
                        reads.load(Ordering::SeqCst)
                    ));
                }
                timeout_future(Duration::from_millis(100)).await;
            }
            timeout_future(Duration::from_millis(500)).await;
            let items = registered_items(&conn).await?;
            if !items.contains(&entry) {
                return Err(format!("the watcher dropped {entry} after reading its properties; it lists {items:?}"));
            }
            Ok(vec![
                format!("watcher_pid={watcher_pid}"),
                format!("item={entry}"),
                format!("property_reads={}", reads.load(Ordering::SeqCst)),
            ])
        })
    }
}
