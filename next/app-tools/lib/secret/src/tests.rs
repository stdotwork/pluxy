use super::*;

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

#[test]
fn a_secret_is_zeroised_when_dropped() {
    fn zeroised_on_drop<T: ZeroizeOnDrop>() {}
    zeroised_on_drop::<Secret>();
}
