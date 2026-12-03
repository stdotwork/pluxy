use super::*;

const WRAP_CHARS: i32 = 48;
const PADDING: i32 = 24;
const WORDS_SCROLL_AFTER: usize = 1600;
const WORDS_MAX_HEIGHT: i32 = 420;
const DETAILS_MAX_HEIGHT: i32 = 220;
const VALUE_CHARS: i32 = 36;

struct Palette {
    surface: &'static str,
    raised: &'static str,
    text: &'static str,
    muted: &'static str,
    border: &'static str,
    accent: &'static str,
    accent_hover: &'static str,
    accent_text: &'static str,
    warn_surface: &'static str,
    warn_text: &'static str,
}

const LIGHT: Palette = Palette {
    surface: "#ffffff",
    raised: "#f6f6f7",
    text: "#18181b",
    muted: "#6b6b73",
    border: "#e6e6e9",
    accent: "#2f5bea",
    accent_hover: "#2950ce",
    accent_text: "#ffffff",
    warn_surface: "alpha(#c26a06, 0.08)",
    warn_text: "#9d4a0c",
};

const DARK: Palette = Palette {
    surface: "#161618",
    raised: "#1c1c1f",
    text: "#f2f2f4",
    muted: "#9898a1",
    border: "#242428",
    accent: "#4369d9",
    accent_hover: "#3b5cbf",
    accent_text: "#ffffff",
    warn_surface: "alpha(#f5b42a, 0.16)",
    warn_text: "#fac743",
};

fn css(p: &Palette) -> String {
    format!(
        r#"
.pluxy-confirm {{
  background-color: {surface};
  color: {text};
  font-family: "Inter Variable", "Inter", sans-serif;
  font-size: 14px;
}}
.pluxy-confirm label {{ color: {text}; }}
.pluxy-confirm label selection {{ background-color: alpha({accent}, 0.25); color: {text}; }}
.pluxy-confirm .pluxy-title {{ font-size: 16px; font-weight: 600; }}
.pluxy-confirm .pluxy-facts {{ color: {muted}; font-size: 12px; }}
.pluxy-confirm .pluxy-head {{ font-weight: 600; }}
.pluxy-confirm .pluxy-dot {{ color: {muted}; }}
.pluxy-confirm .pluxy-callout {{ border-radius: 8px; }}
.pluxy-confirm .pluxy-callout.pluxy-warn {{ background-color: {warn_surface}; }}
.pluxy-confirm .pluxy-callout.pluxy-warn label {{ color: {warn_text}; font-size: 12px; }}
.pluxy-confirm .pluxy-callout.pluxy-muted {{ background-color: {raised}; }}
.pluxy-confirm .pluxy-callout.pluxy-muted label {{ color: {muted}; font-size: 12px; }}
.pluxy-confirm expander title label {{ color: {muted}; }}
.pluxy-confirm expander title arrow {{ color: {muted}; }}
.pluxy-confirm scrolledwindow, .pluxy-confirm viewport {{ background-color: transparent; border: none; }}
.pluxy-confirm .pluxy-details {{
  background-color: {raised};
  border: 1px solid {border};
  border-radius: 8px;
}}
.pluxy-confirm .pluxy-row-label {{ color: {muted}; font-size: 12px; }}
.pluxy-confirm .pluxy-row-value {{ font-size: 12px; }}
.pluxy-confirm checkbutton label {{ color: {text}; }}
.pluxy-confirm check {{
  background-image: none;
  background-color: {surface};
  border: 1px solid {muted};
  border-radius: 4px;
  box-shadow: none;
  color: {accent_text};
}}
.pluxy-confirm check:checked {{ background-color: {accent}; border-color: {accent}; }}
.pluxy-confirm button {{
  min-height: 20px;
  padding: 6px 14px;
  border-radius: 8px;
  border: 1px solid transparent;
  background-image: none;
  box-shadow: none;
  text-shadow: none;
  -gtk-icon-shadow: none;
  -gtk-outline-radius: 8px;
}}
.pluxy-confirm button label {{ font-weight: 500; }}
.pluxy-confirm button.pluxy-quiet {{ background-color: transparent; }}
.pluxy-confirm button.pluxy-quiet label {{ color: {text}; }}
.pluxy-confirm button.pluxy-quiet:hover {{ background-color: {raised}; }}
.pluxy-confirm button.pluxy-primary {{ background-color: {accent}; border-color: {accent}; }}
.pluxy-confirm button.pluxy-primary label {{ color: {accent_text}; }}
.pluxy-confirm button.pluxy-primary:hover {{ background-color: {accent_hover}; border-color: {accent_hover}; }}
.pluxy-confirm button.pluxy-primary:disabled {{ background-color: alpha({accent}, 0.64); border-color: transparent; }}
.pluxy-confirm button.pluxy-primary:disabled label {{ color: alpha({accent_text}, 0.8); }}
"#,
        surface = p.surface,
        raised = p.raised,
        text = p.text,
        muted = p.muted,
        border = p.border,
        accent = p.accent,
        accent_hover = p.accent_hover,
        accent_text = p.accent_text,
        warn_surface = p.warn_surface,
        warn_text = p.warn_text,
    )
}

pub(super) fn prefers_dark() -> bool {
    gtk::Settings::default().is_some_and(|s| {
        s.is_gtk_application_prefer_dark_theme()
            || s.gtk_theme_name()
                .is_some_and(|n| n.to_lowercase().ends_with("-dark"))
    })
}

fn style(widget: &gtk::Widget, provider: &gtk::CssProvider) {
    widget
        .style_context()
        .add_provider(provider, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
    if let Some(c) = widget.downcast_ref::<gtk::Container>() {
        c.forall(|child| style(child, provider));
    }
}

fn class(widget: &impl IsA<gtk::Widget>, name: &str) {
    widget.as_ref().style_context().add_class(name);
}

fn words(text: &str, name: &str, chars: i32) -> gtk::Label {
    let l = gtk::Label::new(None);
    l.set_text(text);
    l.set_xalign(0.0);
    l.set_yalign(0.0);
    l.set_line_wrap(true);
    l.set_line_wrap_mode(gtk::pango::WrapMode::WordChar);
    l.set_width_chars(chars);
    l.set_max_width_chars(chars);
    class(&l, name);
    l
}

fn callout(c: &Callout) -> gtk::Box {
    let b = gtk::Box::new(gtk::Orientation::Horizontal, 0);
    class(&b, "pluxy-callout");
    class(
        &b,
        match c.tone {
            Tone::Warn => "pluxy-warn",
            Tone::Muted => "pluxy-muted",
        },
    );
    let text = words(&c.text, "pluxy-callout-text", WRAP_CHARS - 4);
    text.set_margin_top(10);
    text.set_margin_bottom(10);
    text.set_margin_start(12);
    text.set_margin_end(12);
    b.pack_start(&text, true, true, 0);
    b
}

fn bullet(text: &str) -> gtk::Box {
    let b = gtk::Box::new(gtk::Orientation::Horizontal, 8);
    let dot = gtk::Label::new(None);
    dot.set_text("•");
    dot.set_yalign(0.0);
    dot.set_margin_start(4);
    class(&dot, "pluxy-dot");
    b.pack_start(&dot, false, false, 0);
    b.pack_start(&words(text, "pluxy-bullet", WRAP_CHARS - 3), true, true, 0);
    b
}

fn details(rows: &[(&'static str, String)]) -> gtk::Expander {
    let grid = gtk::Grid::new();
    grid.set_row_spacing(6);
    grid.set_column_spacing(12);
    grid.set_border_width(12);
    for (i, (label, value)) in rows.iter().enumerate() {
        let top = i32::try_from(i).unwrap_or(i32::MAX);
        let name = gtk::Label::new(None);
        name.set_text(label);
        name.set_xalign(0.0);
        name.set_yalign(0.0);
        name.set_line_wrap(true);
        name.set_max_width_chars(16);
        class(&name, "pluxy-row-label");
        let shown = words(value, "pluxy-row-value", VALUE_CHARS);
        shown.set_selectable(true);
        shown.set_hexpand(true);
        grid.attach(&name, 0, top, 1, 1);
        grid.attach(&shown, 1, top, 1, 1);
    }
    let scroll = gtk::ScrolledWindow::new(None::<&gtk::Adjustment>, None::<&gtk::Adjustment>);
    scroll.set_policy(gtk::PolicyType::Never, gtk::PolicyType::Automatic);
    scroll.set_propagate_natural_height(true);
    scroll.set_max_content_height(DETAILS_MAX_HEIGHT);
    scroll.add(&grid);
    let frame = gtk::Box::new(gtk::Orientation::Vertical, 0);
    frame.set_margin_top(8);
    class(&frame, "pluxy-details");
    frame.pack_start(&scroll, true, true, 0);
    let expander = gtk::Expander::new(Some(text::DETAILS));
    expander.set_expanded(false);
    expander.add(&frame);
    expander
}

fn words_length(view: &View) -> usize {
    [&view.title, &view.facts, &view.summary]
        .into_iter()
        .chain(view.callout.as_ref().map(|c| &c.text))
        .chain(view.effects.iter())
        .map(|s| s.chars().count())
        .sum()
}

pub(super) struct Built {
    pub dialog: gtk::Dialog,
    pub remember: gtk::CheckButton,
}

pub(super) fn dialog(view: &View, confirm: &str, remember: Option<&str>, dark: bool) -> Built {
    let dialog = gtk::Dialog::with_buttons(
        Some(text::CONFIRM_TITLE),
        None::<&gtk::Window>,
        gtk::DialogFlags::MODAL,
        &[
            (text::CANCEL, gtk::ResponseType::Cancel),
            (confirm, gtk::ResponseType::Accept),
        ],
    );
    dialog.set_default_response(gtk::ResponseType::Cancel);
    dialog.set_resizable(false);
    class(&dialog, "pluxy-confirm");
    let body = gtk::Box::new(gtk::Orientation::Vertical, 12);
    body.set_margin_top(PADDING - 2);
    body.set_margin_start(PADDING);
    body.set_margin_end(PADDING);
    body.set_margin_bottom(8);
    let head = gtk::Box::new(gtk::Orientation::Vertical, 4);
    head.pack_start(
        &words(&view.title, "pluxy-title", WRAP_CHARS),
        false,
        false,
        0,
    );
    if !view.facts.is_empty() {
        head.pack_start(
            &words(&view.facts, "pluxy-facts", WRAP_CHARS),
            false,
            false,
            0,
        );
    }
    let words_box = gtk::Box::new(gtk::Orientation::Vertical, 12);
    words_box.pack_start(&head, false, false, 0);
    if !view.summary.is_empty() {
        words_box.pack_start(
            &words(&view.summary, "pluxy-summary", WRAP_CHARS),
            false,
            false,
            0,
        );
    }
    if let Some(c) = &view.callout {
        words_box.pack_start(&callout(c), false, false, 0);
    }
    if !view.effects.is_empty() {
        let can = gtk::Box::new(gtk::Orientation::Vertical, 8);
        can.pack_start(
            &words(text::GO_AHEAD, "pluxy-head", WRAP_CHARS),
            false,
            false,
            0,
        );
        for e in &view.effects {
            can.pack_start(&bullet(e), false, false, 0);
        }
        words_box.pack_start(&can, false, false, 0);
    }
    if words_length(view) > WORDS_SCROLL_AFTER {
        let scroll = gtk::ScrolledWindow::new(None::<&gtk::Adjustment>, None::<&gtk::Adjustment>);
        scroll.set_policy(gtk::PolicyType::Never, gtk::PolicyType::Automatic);
        scroll.set_min_content_height(WORDS_MAX_HEIGHT);
        scroll.set_max_content_height(WORDS_MAX_HEIGHT);
        scroll.add(&words_box);
        body.pack_start(&scroll, true, true, 0);
    } else {
        body.pack_start(&words_box, false, false, 0);
    }
    if !view.details.is_empty() {
        body.pack_start(&details(&view.details), false, false, 0);
    }
    let check = gtk::CheckButton::with_mnemonic(remember.unwrap_or(""));
    if remember.is_some() {
        body.pack_start(&check, false, false, 0);
    }
    let content = dialog.content_area();
    content.set_border_width(0);
    content.set_spacing(0);
    content.pack_start(&body, true, true, 0);
    if let Some(cancel) = dialog.widget_for_response(gtk::ResponseType::Cancel) {
        class(&cancel, "pluxy-quiet");
        if let Some(bar) = cancel.parent() {
            bar.set_margin_start(PADDING);
            bar.set_margin_end(PADDING);
            bar.set_margin_top(8);
            bar.set_margin_bottom(PADDING - 4);
            if let Some(b) = bar.downcast_ref::<gtk::Box>() {
                b.set_spacing(8);
            }
        }
    }
    if let Some(ok) = dialog.widget_for_response(gtk::ResponseType::Accept) {
        class(&ok, "pluxy-primary");
    }
    let provider = gtk::CssProvider::new();
    let palette = if dark { &DARK } else { &LIGHT };
    if provider.load_from_data(css(palette).as_bytes()).is_ok() {
        style(dialog.upcast_ref(), &provider);
    }
    Built {
        dialog,
        remember: check,
    }
}
