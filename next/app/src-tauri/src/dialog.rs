use std::time::Duration;
use zeroize::Zeroizing;

pub(crate) type Id = u32;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(crate) enum After {
    Close,
    Stay,
}

pub(crate) trait Controls {
    fn checked(&self) -> bool;
    fn take_secret(&mut self) -> Zeroizing<String>;
    fn set_button(&mut self, id: Id, label: &str, enabled: bool);
}

pub(crate) type OnButton = Box<dyn FnMut(&mut dyn Controls, Id) -> After>;

pub(crate) struct Spec {
    pub title: String,
    pub text: Option<String>,
    pub review: Option<String>,
    pub value: Option<zeroize::Zeroizing<String>>,
    pub secret: bool,
    pub check: Option<String>,
    pub rows: Vec<(String, Id, String)>,
    pub buttons: Vec<(Id, String)>,
    pub default: Option<Id>,
    pub cancel: Option<Id>,
    pub focus: Option<Id>,
    pub delay: Option<Id>,
    pub lifetime: Option<Duration>,
    pub watch: Option<Box<dyn FnMut() -> bool>>,
    pub area: (f64, f64),
    pub on_button: OnButton,
    pub on_shown: Option<Box<dyn FnOnce(bool)>>,
}

impl Spec {
    pub(crate) fn new(title: &str, on_button: OnButton) -> Spec {
        Spec {
            title: title.into(),
            text: None,
            review: None,
            value: None,
            secret: false,
            check: None,
            rows: Vec::new(),
            buttons: Vec::new(),
            default: None,
            cancel: None,
            focus: None,
            delay: None,
            lifetime: None,
            watch: None,
            area: (0.0, 0.0),
            on_button,
            on_shown: None,
        }
    }
}
