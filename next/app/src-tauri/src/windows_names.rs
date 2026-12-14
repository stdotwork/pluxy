// https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file
/// Whether Windows reads `name` as a device, where a path naming it opens the device in any
/// folder: `CON`, `PRN`, `AUX`, `NUL`, `CONIN$`, `CONOUT$`, `COM1` to `COM9` and `LPT1` to `LPT9`
/// (the digit also `¹`, `²` or `³`), in any ASCII case, alone or followed by an extension
/// (`NUL.txt` is `NUL`). Windows drops trailing spaces as it reads a path.
pub(crate) fn windows_device(name: &str) -> bool {
    let stem = name
        .split('.')
        .next()
        .unwrap_or("")
        .trim_end_matches(' ')
        .to_ascii_uppercase();
    if matches!(
        stem.as_str(),
        "CON" | "PRN" | "AUX" | "NUL" | "CONIN$" | "CONOUT$"
    ) {
        return true;
    }
    let Some(digit) = stem
        .strip_prefix("COM")
        .or_else(|| stem.strip_prefix("LPT"))
    else {
        return false;
    };
    let mut digit = digit.chars();
    matches!(
        (digit.next(), digit.next()),
        (Some('1'..='9' | '¹' | '²' | '³'), None)
    )
}

#[cfg(test)]
mod tests {
    use super::windows_device;

    #[test]
    fn windows_device_answers_the_shared_table() {
        let cases: serde_json::Value = serde_json::from_str(include_str!(
            "../../../internal/toolenv/testdata/windows_device_names.json"
        ))
        .unwrap();
        let cases = cases.as_array().unwrap();
        assert!(!cases.is_empty());
        for c in cases {
            let name = c["name"].as_str().unwrap();
            let reserved = c["reserved"].as_bool().unwrap();
            assert_eq!(windows_device(name), reserved, "{name:?}");
        }
    }
}
