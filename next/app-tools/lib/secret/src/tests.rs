use super::*;
use std::alloc::{GlobalAlloc, Layout, System};
use std::sync::atomic::{AtomicBool, Ordering};

const VALUE: &str = "sk-pluxy-0123456789";

#[derive(Debug)]
struct Holder {
    key: Secret,
}

#[test]
fn no_printed_form_shows_the_value() {
    let s = Secret::new(VALUE);
    let h = Holder {
        key: Secret::new(VALUE),
    };
    assert_eq!(h.key.expose(), VALUE);
    let shown = [
        format!("{s}"),
        format!("{s:?}"),
        format!("{s:#?}"),
        format!("{s:>40}"),
        format!("{h:?}"),
        format!("{h:#?}"),
        s.to_string(),
    ];
    for text in shown {
        assert!(!text.contains(VALUE), "{text}");
        assert!(!text.contains("0123"), "{text}");
        assert!(text.contains(MASK), "{text}");
    }
    assert_eq!(format!("{s}"), MASK);
    assert_eq!(format!("{s:?}"), "Secret([redacted])");
}

#[test]
fn expose_gives_the_value_and_empty_is_empty() {
    assert_eq!(Secret::new(VALUE).expose(), VALUE);
    assert_eq!(Secret::from(VALUE.to_string()).expose(), VALUE);
    assert!(Secret::default().is_empty());
    assert!(Secret::new("").is_empty());
    assert!(!Secret::new(VALUE).is_empty());
}

#[test]
fn values_are_equal_when_they_hold_the_same_secret() {
    assert_eq!(Secret::new(VALUE), Secret::new(VALUE));
    assert_ne!(Secret::new(VALUE), Secret::new("sk-pluxy-0123456780"));
    assert_ne!(Secret::new(VALUE), Secret::new("sk-pluxy"));
    assert_eq!(Secret::default(), Secret::new(""));
}

const LEAK_CHECKED: &str = "zeroise-me-0123456789-abcdefghijklmnop";

static SEEN_AT_FREE: AtomicBool = AtomicBool::new(false);

struct Spy;

unsafe impl GlobalAlloc for Spy {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        System.alloc(layout)
    }

    unsafe fn dealloc(&self, ptr: *mut u8, layout: Layout) {
        if layout.size() == LEAK_CHECKED.len() {
            let block = std::slice::from_raw_parts(ptr, layout.size());
            if block == LEAK_CHECKED.as_bytes() {
                SEEN_AT_FREE.store(true, Ordering::SeqCst);
            }
        }
        System.dealloc(ptr, layout)
    }
}

#[global_allocator]
static SPY: Spy = Spy;

fn left_in_memory_when_freed(make: impl FnOnce()) -> bool {
    SEEN_AT_FREE.store(false, Ordering::SeqCst);
    make();
    SEEN_AT_FREE.load(Ordering::SeqCst)
}

#[test]
fn a_secret_is_zeroised_before_its_memory_is_freed() {
    let mut text = String::with_capacity(LEAK_CHECKED.len());
    text.push_str(LEAK_CHECKED);
    assert!(
        left_in_memory_when_freed(move || drop(text)),
        "the check cannot see a value left in freed memory"
    );
    let mut text = String::with_capacity(LEAK_CHECKED.len());
    text.push_str(LEAK_CHECKED);
    assert!(
        !left_in_memory_when_freed(move || drop(Secret::new(text))),
        "a dropped secret was still in memory when it was freed"
    );
}
