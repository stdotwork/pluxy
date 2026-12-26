#[cfg(target_os = "linux")]
use crate::confirmation::native::{key, window};
#[cfg(target_os = "linux")]
use crate::native_test::log;
use crate::native_test::ui::{self, Key};
use crate::native_test::{eval, wait_for};
#[cfg(target_os = "linux")]
use gtk::prelude::*;
use serde_json::{json, Value};
#[cfg(target_os = "linux")]
use std::fs;
#[cfg(target_os = "linux")]
use std::path::PathBuf;
#[cfg(target_os = "linux")]
use std::sync::mpsc;
use std::time::Duration;
#[cfg(target_os = "linux")]
use tauri::Manager;
use tauri::{AppHandle, Webview};

const DIALOG: &str = crate::confirmation::text::CONFIRM_TITLE;

#[cfg(target_os = "linux")]
fn env(name: &str) -> Result<String, String> {
    std::env::var(name).map_err(|_| format!("{name} is not set"))
}

pub(crate) fn click(main: &Webview, selector: &str) -> Result<(), String> {
    let js = format!(
        "(e => {{ const t = e?.matches('button, input, a') ? e : e?.querySelector('button'); \
         if (!t || t.disabled) return false; t.click(); return true; }})(document.querySelector({}))",
        json!(selector)
    );
    wait_for(&format!("something to click at {selector}"), || {
        eval(main, &js).filter(|v| v == true)
    })
    .map(|_| ())
}

pub(crate) fn wait_attr(
    main: &Webview,
    what: &str,
    selector: &str,
    attr: &str,
    want: &str,
) -> Result<(), String> {
    let expr = format!(
        "document.querySelector({})?.dataset[{}] ?? null",
        json!(selector),
        json!(attr)
    );
    wait_for(what, || eval(main, &expr).filter(|v| v == want).map(|_| ()))
        .map_err(|e| format!("{e}: {selector} {attr} is {:?}", eval(main, &expr)))
}

pub(crate) fn attr(main: &Webview, selector: &str, attr: &str) -> Value {
    eval(
        main,
        &format!(
            "document.querySelector({})?.dataset[{}] ?? null",
            json!(selector),
            json!(attr)
        ),
    )
    .unwrap_or(Value::Null)
}

pub(crate) fn dialog_text(app: &AppHandle) -> Result<String, String> {
    Ok(ui::texts(app, DIALOG)?.join("\n"))
}

fn ask_source(app: &AppHandle, main: &Webview, url: &str) -> Result<String, String> {
    main.eval(format!(
        "{{ const i = document.querySelector('[data-part=release-source-input]'); i.value = {}; \
         i.dispatchEvent(new Event('input', {{bubbles: true}})); }}",
        json!(url)
    ))
    .map_err(|e| e.to_string())?;
    std::thread::sleep(Duration::from_millis(200));
    click(main, "[data-part=release-source-change]")?;
    wait_for("the feed change's native confirmation", || {
        ui::shown(app, DIALOG).then_some(())
    })?;
    let text = dialog_text(app)?;
    if !text.contains(url) {
        return Err(format!(
            "the native confirmation does not show {url}: {text}"
        ));
    }
    wait_attr(
        main,
        "the change shown waiting",
        "[data-part=release-source]",
        "changing",
        "true",
    )?;
    Ok(text)
}

pub(crate) fn set_source(app: &AppHandle, main: &Webview, url: &str) -> Result<(), String> {
    wait_for("the Updates page", || {
        eval(
            main,
            "document.querySelector('[data-part=release-source-input]') !== null",
        )
        .filter(|v| v == true)
    })?;
    ask_source(app, main, url)?;
    ui::press(app, DIALOG, Key::Access('o'))?;
    wait_attr(
        main,
        "the confirmed feed",
        "[data-part=release-source]",
        "source",
        url,
    )
}

#[cfg(target_os = "linux")]
fn browser_log(path: &str) -> Vec<String> {
    fs::read_to_string(path)
        .unwrap_or_default()
        .lines()
        .map(String::from)
        .collect()
}

#[cfg(target_os = "linux")]
const NOTES_DOM: &str = "({href: location.href, scripts: document.scripts.length, \
    images: document.images.length, embedded: document.querySelectorAll('iframe, object, embed, frame, form, input').length, \
    handlers: [...document.querySelectorAll('*')].filter(e => [...e.attributes].some(a => a.name.startsWith('on'))).length, \
    links: [...document.links].map(a => a.href), heading: document.querySelector('main h2')?.textContent ?? null, \
    text: document.body.innerText, ran: window.__hostileRan ?? null, \
    internals: typeof window.__TAURI_INTERNALS__?.invoke === 'function'})";

#[cfg(target_os = "linux")]
fn area(main: &Webview, product: &str) -> Value {
    eval(
        main,
        &format!(
            "(() => {{ const r = document.querySelector('[data-part=release-notes][data-product={product}]')?.getBoundingClientRect(); \
             return r ? {{x: r.left, y: r.top, width: r.width, height: r.height}} : null; }})()"
        ),
    )
    .unwrap_or(Value::Null)
}

#[cfg(target_os = "linux")]
fn placed(app: &AppHandle, label: &str) -> Result<Value, String> {
    let (tx, rx) = mpsc::channel();
    let l = label.to_string();
    app.run_on_main_thread(move || {
        let _ = tx.send(crate::place::allocation(&l));
    })
    .map_err(|e| e.to_string())?;
    Ok(json!(rx
        .recv_timeout(Duration::from_secs(5))
        .ok()
        .flatten()))
}

#[cfg(target_os = "linux")]
fn near(a: &Value, b: &Value) -> bool {
    ["x", "y", "width", "height"].iter().all(
        |k| matches!((a[k].as_f64(), b[k].as_f64()), (Some(x), Some(y)) if (x - y).abs() <= 2.0),
    )
}

#[cfg(target_os = "linux")]
pub(crate) fn run(
    app: &AppHandle,
    main: &Webview,
    probe: impl Fn(&Webview) -> Result<Value, String>,
) -> Result<(), String> {
    let feed = env("PLUXY_APP_TEST_FEED")?;
    let other = env("PLUXY_APP_TEST_FEED_OTHER")?;
    let base = feed.trim_end_matches("/feed.json").to_string();
    let browser = env("PLUXY_APP_TEST_BROWSER_LOG")?;
    let offline = env("PLUXY_APP_TEST_FEED_OFFLINE")?;
    let settings: PathBuf = app
        .path()
        .app_config_dir()
        .map_err(|e| e.to_string())?
        .join("release.json");
    let mut evidence = json!({});

    main.eval("location.hash = '#/settings/updates/app'")
        .map_err(|e| e.to_string())?;
    wait_for("the Updates page", || {
        eval(
            main,
            "document.querySelector('[data-part=release-check]') !== null",
        )
        .filter(|v| v == true)
    })?;
    wait_attr(
        main,
        "no feed at first",
        "[data-part=release-source]",
        "source",
        "",
    )?;
    evidence["no_default"] = json!(!settings.exists());

    ask_source(app, main, &feed)?;
    key(DIALOG, "alt+o")?;
    wait_attr(
        main,
        "the confirmed feed",
        "[data-part=release-source]",
        "source",
        &feed,
    )?;
    let kept: Value = serde_json::from_slice(&fs::read(&settings).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    evidence["confirmed"] = json!(kept["source"] == feed);

    click(main, "[data-part=release-check]")?;
    let app_card = "[data-part=release-product][data-product=app]";
    let core_card = "[data-part=release-product][data-product=core]";
    wait_attr(
        main,
        "the app's stable release",
        app_card,
        "latest",
        "0.2.0",
    )?;
    wait_attr(main, "core's stable release", core_card, "latest", "1.4.0")?;
    evidence["stable"] = json!({
        "app": attr(main, app_card, "latest"), "core": attr(main, core_card, "latest"),
        "installed_app": attr(main, app_card, "installed"),
    });
    let reason = wait_for("the updater's reason", || {
        Some(attr(main, "[data-part=app-update]", "reason"))
            .filter(|r| r.as_str().is_some_and(|s| !s.is_empty()))
    })?;
    main.eval("window.__updateCall = null; window.__TAURI_INTERNALS__.invoke('app_update_start').then(() => window.__updateCall = {ok: true}, e => window.__updateCall = {ok: false, error: String(e)})")
        .map_err(|e| e.to_string())?;
    let call = wait_for("app_update_start to answer", || {
        eval(main, "window.__updateCall").filter(|v| !v.is_null())
    })?;
    evidence["updater"] = json!({
        "reason": reason,
        "offered": eval(main, "document.querySelector('[data-part=app-update-now]') !== null"),
        "call": call,
    });
    let checked = attr(main, "[data-part=release-checked]", "at");
    if checked.as_str().is_none_or(str::is_empty) {
        return Err("no check time shown".into());
    }

    let before = fs::read(&settings).map_err(|e| e.to_string())?;
    ask_source(app, main, &other)?;
    key(DIALOG, "alt+c")?;
    wait_attr(
        main,
        "the cancelled change to settle",
        "[data-part=release-source]",
        "changing",
        "false",
    )?;
    evidence["cancel_kept"] = json!(
        attr(main, "[data-part=release-source]", "source") == feed
            && fs::read(&settings).map_err(|e| e.to_string())? == before
            && attr(main, app_card, "latest") == "0.2.0"
    );

    ask_source(app, main, &other)?;
    let channel_disabled = eval(
        main,
        "[...document.querySelectorAll('[data-part=release-channel] input')].every(i => i.matches(':disabled'))",
    );
    main.eval("window.__channelSet = null; window.__TAURI_INTERNALS__.invoke('release_channel_set', {channel: 'stable'}).then(() => window.__channelSet = true, e => window.__channelSet = String(e))")
        .map_err(|e| e.to_string())?;
    let channel_set = wait_for("the direct channel call", || {
        eval(main, "window.__channelSet").filter(|v| !v.is_null())
    })?;
    key(DIALOG, "alt+o")?;
    let voided = wait_for("the voided change shown as an error", || {
        eval(
            main,
            "document.querySelector('[data-part=release-error]')?.textContent ?? null",
        )
        .filter(|t| {
            t.as_str()
                .is_some_and(|t| t.contains("The update source was not changed"))
        })
    })?;
    evidence["voided"] = json!({
        "channel_disabled": channel_disabled, "channel_set": channel_set, "error": voided,
        "kept": attr(main, "[data-part=release-source]", "source") == feed
            && attr(main, "[data-part=release-source]", "changing") == "false",
    });

    click(main, "[data-part=release-channel] input[value=preview]")?;
    wait_attr(
        main,
        "the app's preview release",
        app_card,
        "latest",
        "0.3.0-preview.1",
    )?;
    wait_attr(
        main,
        "core's preview release",
        core_card,
        "latest",
        "1.5.0-rc.1",
    )?;
    evidence["preview"] =
        json!({"app": attr(main, app_card, "latest"), "core": attr(main, core_card, "latest")});

    let notes_sel = "[data-part=release-notes][data-product=app]";
    wait_for("the app's notes webview", || {
        attr(main, notes_sel, "label")
            .as_str()
            .filter(|l| l.starts_with("notes-"))
            .and_then(|l| app.get_webview(l))
    })?;
    let label = attr(main, notes_sel, "label")
        .as_str()
        .unwrap_or_default()
        .to_string();
    let notes = app.get_webview(&label).ok_or("no notes webview")?;
    let dom = wait_for("the notes document", || {
        eval(&notes, NOTES_DOM).filter(|d| d["heading"].is_string())
    })?;
    let good = format!("{base}/notes/0.3.0-preview.1");
    let full = format!("{base}/releases/0.3.0-preview.1");
    evidence["notes"] = json!({
        "label": label, "href": dom["href"], "scripts": dom["scripts"], "images": dom["images"],
        "embedded": dom["embedded"], "handlers": dom["handlers"], "links": dom["links"],
        "heading": dom["heading"], "ran": dom["ran"], "internals": dom["internals"],
        "html_left_out": dom["text"].as_str().is_some_and(|t| t.contains("Bold")
            && !t.contains("__hostileRan") && !t.contains("<script") && !t.contains("<iframe")),
    });
    main.eval("window.__releaseControl = null; window.__TAURI_INTERNALS__.invoke('release_get').then(v => window.__releaseControl = {ok: true, source: v.source}, e => window.__releaseControl = {ok: false, error: String(e)})")
        .map_err(|e| e.to_string())?;
    evidence["control"] = wait_for("the window's control call", || {
        eval(main, "window.__releaseControl").filter(|v| !v.is_null())
    })?;
    evidence["notes_probe"] = probe(&notes)?;

    notes
        .eval(format!(
            "location.href = {}",
            json!(format!("{base}/not-linked"))
        ))
        .map_err(|e| e.to_string())?;
    std::thread::sleep(Duration::from_millis(1500));
    let unlinked = browser_log(&browser);
    notes
        .eval("document.querySelector('main a').click()")
        .map_err(|e| e.to_string())?;
    let opened = wait_for("the browser to get the notes link", || {
        let l = browser_log(&browser);
        (!l.is_empty()).then_some(l)
    })?;
    std::thread::sleep(Duration::from_millis(1100));
    click(main, "[data-part=release-notes-full][data-product=app]")?;
    let full_opened = wait_for("the browser to get the full notes", || {
        let l = browser_log(&browser);
        (l.len() >= 2).then_some(l)
    })?;
    std::thread::sleep(Duration::from_millis(1100));
    notes
        .eval("[...document.querySelectorAll('main a')].find(a => a.href.includes('/escaped/')).click()")
        .map_err(|e| e.to_string())?;
    let escaped_opened = wait_for(
        "the browser to get the link with escaped characters",
        || {
            let l = browser_log(&browser);
            (l.len() >= 3).then_some(l)
        },
    )?;
    evidence["navigation"] = json!({
        "unlinked_opened": unlinked, "opened": opened, "full": full_opened,
        "escaped": escaped_opened,
        "expected": [good, full],
        "stayed": eval(&notes, "location.href").unwrap_or(Value::Null),
    });

    let st = app.state::<crate::App>();
    let css = format!("{}notes.css", dom["href"].as_str().unwrap_or_default());
    notes
        .with_webview(move |pw| {
            use webkit2gtk::WebViewExt;
            let _ = pw.inner().download_uri(&css);
        })
        .map_err(|e| e.to_string())?;
    let downloads = wait_for("the notes download to be refused", || {
        let n = st.notes.lock().unwrap().downloads;
        (n > 0).then_some(n)
    })?;
    main.eval(format!(
        "document.querySelector({}).scrollIntoView({{block: 'center'}})",
        json!(notes_sel)
    ))
    .map_err(|e| e.to_string())?;
    let at = wait_for("the notes webview over its area", || {
        let p = placed(app, &label).ok()?;
        near(&area(main, "app"), &p).then_some(p)
    })?;
    let title = main.window().title().map_err(|e| e.to_string())?;
    let id = wait_for("the app's window", || window(&title))?;
    let (x, y) = (
        at["x"].as_f64().unwrap_or(0.0) + 20.0,
        at["y"].as_f64().unwrap_or(0.0) + 20.0,
    );
    let xdo = |args: &[&str]| {
        std::process::Command::new("xdotool")
            .args(args)
            .status()
            .map_err(|e| e.to_string())
            .and_then(|s| {
                s.success()
                    .then_some(())
                    .ok_or(format!("xdotool {args:?}: {s}"))
            })
    };
    xdo(&[
        "mousemove",
        "--window",
        &id,
        &format!("{x:.0}"),
        &format!("{y:.0}"),
    ])?;
    xdo(&["click", "3"])?;
    let menus = wait_for("the right click on the notes", || {
        let n = st.notes.lock().unwrap().menus;
        (n > 0).then_some(n)
    })?;
    std::thread::sleep(Duration::from_millis(500));
    let (tx, rx) = mpsc::channel();
    app.run_on_main_thread(move || {
        let shown = gtk::Window::list_toplevels().into_iter().any(|w| {
            w.is_visible()
                && w.downcast_ref::<gtk::Container>()
                    .is_some_and(|c| c.children().iter().any(|m| m.is::<gtk::Menu>()))
        });
        let _ = tx.send(shown);
    })
    .map_err(|e| e.to_string())?;
    let menu_shown = rx
        .recv_timeout(Duration::from_secs(5))
        .map_err(|e| e.to_string())?;
    let home = PathBuf::from(env("HOME")?);
    let saved = [
        gtk::glib::user_special_dir(gtk::glib::UserDirectory::Downloads),
        Some(home.join("Downloads")),
        Some(home),
    ]
    .into_iter()
    .flatten()
    .any(|d| d.join("notes.css").exists());
    evidence["downloads"] = json!({
        "refused": downloads, "saved": saved, "right_clicks": menus, "menu_shown": menu_shown,
    });

    let geometry = "(() => { const r = document.querySelector('[data-part=release-notes][data-product=app]').getBoundingClientRect(); \
        const m = document.querySelector('[data-part=release-notes][data-product=app]').closest('[data-pane]'); const p = m.getBoundingClientRect(); const v = document.documentElement; \
        return {left: r.left, top: r.top, right: r.right, bottom: r.bottom, nav: p.top, pane_left: p.left, \
        pane_right: p.right, pane_bottom: p.bottom, view_width: v.clientWidth, view_height: v.clientHeight, \
        scroll: m.scrollTop}; })()";
    let shows = |g: &Value| -> Value {
        let f = |k: &str| g[k].as_f64().unwrap_or(f64::NAN);
        let (x, y) = (f("left").max(f("pane_left")), f("top").max(f("nav")));
        let (w, h) = (
            f("right").min(f("pane_right")).min(f("view_width")) - x,
            f("bottom").min(f("pane_bottom")).min(f("view_height")) - y,
        );
        if w >= 1.0 && h >= 1.0 {
            json!({"x": x, "y": y, "width": w, "height": h})
        } else {
            Value::Null
        }
    };

    let toggle = "[data-part=release-notes-toggle][data-product=app]";
    let first = area(main, "app");
    let first_follows = near(&first, &placed(app, &label)?);
    click(main, toggle)?;
    wait_for("Hide to close the notes webview", || {
        (app.get_webview(&label).is_none() && attr(main, notes_sel, "label").is_null())
            .then_some(())
    })?;
    click(main, toggle)?;
    let again = wait_for("Show to open a notes webview", || {
        attr(main, notes_sel, "label")
            .as_str()
            .filter(|l| l.starts_with("notes-") && *l != label)
            .and_then(|l| app.get_webview(l).map(|_| l.to_string()))
    })?;
    std::thread::sleep(Duration::from_millis(500));
    let shown_again = shows(&eval(main, geometry).unwrap_or(Value::Null));
    evidence["expand"] = json!({
        "first_follows": first_follows,
        "collapse_closed": true,
        "expand_follows": near(&shown_again, &placed(app, &again)?),
        "area": first,
    });

    main.eval("{ const m = document.querySelector('[data-part=release-notes][data-product=app]').closest('[data-pane]'); m.style.paddingBottom = '3000px'; m.scrollTo(0, 0); }")
        .map_err(|e| e.to_string())?;
    let scrolled = |y: f64| -> Result<Value, String> {
        main.eval(format!(
            "document.querySelector('[data-part=release-notes][data-product=app]').closest('[data-pane]').scrollTo(0, {y})"
        ))
        .map_err(|e| e.to_string())?;
        std::thread::sleep(Duration::from_millis(300));
        let mut last = json!(null);
        wait_for(&format!("the notes webview placed at scroll {y}"), || {
            let g = eval(main, geometry)?;
            let want = shows(&g);
            let got = placed(app, &again).ok()?;
            let ok = if want.is_null() {
                got.is_null()
            } else {
                near(&want, &got)
            };
            last = json!({"geometry": g, "want": want, "placed": got});
            ok.then(|| last.clone())
        })
        .map_err(|e| format!("{e}: {last}"))
    };
    let top_of_page = scrolled(0.0)?;
    let from_page_top = top_of_page["geometry"]["top"].as_f64().unwrap_or(0.0)
        - top_of_page["geometry"]["nav"].as_f64().unwrap_or(0.0);
    let in_view = (from_page_top - 100.0).max(0.0);
    let whole = scrolled(in_view)?;
    let partly = scrolled((from_page_top + 100.0).max(0.0))?;
    let hidden = scrolled(from_page_top + 1000.0)?;
    let back = scrolled(in_view)?;
    main.eval("{ const m = document.querySelector('[data-part=release-notes][data-product=app]').closest('[data-pane]'); m.style.paddingBottom = ''; m.scrollTo(0, 0); }")
        .map_err(|e| e.to_string())?;
    evidence["scrolled"] = json!({
        "whole": whole, "partly": partly, "hidden": hidden, "back": back,
    });

    fs::write(&offline, b"").map_err(|e| e.to_string())?;
    wait_for("the feed to go offline", || {
        std::path::Path::new(&format!("{offline}-done"))
            .exists()
            .then_some(())
    })?;
    let shown = "(() => { const r = document.querySelector('[data-part=release-notes][data-product=app]').getBoundingClientRect(); \
        const p = document.querySelector('[data-part=release-notes][data-product=app]').closest('[data-pane]').getBoundingClientRect(); \
        const v = document.documentElement; const x = Math.max(r.left, p.left, 0), y = Math.max(r.top, p.top, 0); \
        const w = Math.min(r.right, p.right, v.clientWidth) - x, h = Math.min(r.bottom, p.bottom, v.clientHeight) - y; \
        return w >= 1 && h >= 1 ? {x, y, width: w, height: h} : null; })()";
    let area_before = area(main, "app");
    click(main, "[data-part=release-check]")?;
    wait_attr(
        main,
        "the offline error",
        "[data-part=release-problem]",
        "offline",
        "true",
    )?;
    let area_after = area(main, "app");
    main.eval("document.querySelector('[data-part=release-notes][data-product=app]').scrollIntoView({block: 'center'})")
        .map_err(|e| e.to_string())?;
    let mut last = json!(null);
    let under_notice = wait_for("the notes webview over its area under the notice", || {
        let want = eval(main, shown)?;
        let got = placed(app, &again).ok()?;
        last = json!({"want": want, "placed": got});
        near(&want, &got).then(|| last.clone())
    })
    .map_err(|e| format!("{e}: {last}"))?;
    evidence["offline"] = json!({
        "kept": attr(main, app_card, "latest") == "0.3.0-preview.1",
        "same_time": attr(main, "[data-part=release-checked]", "at") == checked,
        "message": eval(main, "document.querySelector('[data-part=release-problem]')?.textContent ?? null"),
        "area_moved": (area_after["y"].as_f64().unwrap_or(0.0) - area_before["y"].as_f64().unwrap_or(0.0)).abs() > 2.0,
        "area_before": area_before, "area_after": area_after, "webview": under_notice,
    });

    main.eval("location.hash = '#/home'")
        .map_err(|e| e.to_string())?;
    wait_for("the notes webviews to close", || {
        app.webviews()
            .keys()
            .all(|l| !l.starts_with("notes-"))
            .then_some(())
    })?;
    evidence["closed"] = json!(true);
    log("release", evidence);
    Ok(())
}
