pub fn tokens(src: &str) -> Vec<String> {
    let c: Vec<char> = src.chars().collect();
    let mut out = Vec::new();
    let mut i = 0;
    let word = |ch: char| ch.is_alphanumeric() || ch == '_' || ch == '$';
    while i < c.len() {
        let ch = c[i];
        if ch.is_whitespace() {
            i += 1;
        } else if ch == '/' && c.get(i + 1) == Some(&'/') {
            while i < c.len() && c[i] != '\n' {
                i += 1;
            }
        } else if ch == '/' && c.get(i + 1) == Some(&'*') {
            let mut depth = 0;
            while i < c.len() {
                if c[i] == '/' && c.get(i + 1) == Some(&'*') {
                    depth += 1;
                    i += 2;
                } else if c[i] == '*' && c.get(i + 1) == Some(&'/') {
                    depth -= 1;
                    i += 2;
                    if depth == 0 {
                        break;
                    }
                } else {
                    i += 1;
                }
            }
        } else if word(ch) {
            let start = i;
            while i < c.len() && word(c[i]) {
                i += 1;
            }
            let ident: String = c[start..i].iter().collect();
            let prefix = matches!(ident.as_str(), "r" | "b" | "c" | "br" | "cr");
            let hashes = c[i..].iter().take_while(|x| **x == '#').count();
            if prefix && c.get(i + hashes) == Some(&'"') {
                let raw = ident.contains('r');
                let open = i + hashes + 1;
                i = open;
                loop {
                    match c.get(i) {
                        None => break,
                        Some('\\') if !raw => i += 2,
                        Some('"')
                            if c[i + 1..].iter().take_while(|x| **x == '#').count() >= hashes =>
                        {
                            i += 1 + hashes;
                            break;
                        }
                        Some(_) => i += 1,
                    }
                }
                out.push(c[start..i.min(c.len())].iter().collect());
            } else {
                out.push(ident);
            }
        } else if ch == '"' {
            let start = i;
            i += 1;
            while i < c.len() && c[i] != '"' {
                i += if c[i] == '\\' { 2 } else { 1 };
            }
            i += 1;
            out.push(c[start..i.min(c.len())].iter().collect());
        } else if ch == '\'' {
            let start = i;
            if c.get(i + 1) == Some(&'\\') {
                i += 3;
                while i < c.len() && c[i] != '\'' {
                    i += 1;
                }
                i += 1;
                out.push(c[start..i.min(c.len())].iter().collect());
            } else if c.get(i + 2) == Some(&'\'') {
                i += 3;
                out.push(c[start..i].iter().collect());
            } else {
                i += 1;
                while i < c.len() && word(c[i]) {
                    i += 1;
                }
                out.push(c[start..i].iter().collect());
            }
        } else {
            out.push(ch.to_string());
            i += 1;
        }
    }
    out
}

pub fn closing(t: &[String], open: usize) -> usize {
    let mut depth = 0;
    for (i, x) in t.iter().enumerate().skip(open) {
        match x.as_str() {
            "(" | "[" | "{" => depth += 1,
            ")" | "]" | "}" => {
                depth -= 1;
                if depth == 0 {
                    return i;
                }
            }
            _ => {}
        }
    }
    t.len() - 1
}

pub fn item_end(t: &[String], from: usize) -> usize {
    let mut i = from;
    while i < t.len() {
        match t[i].as_str() {
            ";" => return i,
            "(" | "[" => i = closing(t, i),
            "{" => {
                let end = closing(t, i);
                return if t.get(end + 1).map(String::as_str) == Some(";") {
                    end + 1
                } else {
                    end
                };
            }
            _ => {}
        }
        i += 1;
    }
    t.len() - 1
}

pub fn items(t: &[String], own_module: &[&str]) -> Vec<Vec<String>> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < t.len() {
        let mut kept = Vec::new();
        while t[i] == "#" && t.get(i + 1).map(String::as_str) == Some("[") {
            let end = closing(t, i + 1);
            if t.get(i + 2).map(String::as_str) == Some("derive") {
                kept.extend_from_slice(&t[i..=end]);
            }
            i = end + 1;
        }
        let end = item_end(t, i);
        kept.extend_from_slice(&t[i..=end]);
        out.push(normalized(&kept, own_module));
        i = end + 1;
    }
    out
}

fn without(t: &[String], pattern: &[&str]) -> Vec<String> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < t.len() {
        if t.len() - i >= pattern.len() && t[i..i + pattern.len()].iter().eq(pattern.iter()) {
            i += pattern.len();
        } else {
            out.push(t[i].clone());
            i += 1;
        }
    }
    out
}

pub fn normalized(t: &[String], own_module: &[&str]) -> Vec<String> {
    let mut v: Vec<String> = Vec::new();
    let mut i = 0;
    while i < t.len() {
        let x = t[i].as_str();
        let starts_statement = v
            .last()
            .is_none_or(|p| matches!(p.as_str(), "{" | "}" | ";"));
        if x == "pub" {
            i += 1;
            if t.get(i).map(String::as_str) == Some("(") {
                i = closing(t, i) + 1;
            }
        } else if x == "use" && starts_statement && !v.is_empty() {
            while t[i] != ";" {
                i += 1;
            }
            i += 1;
        } else {
            v.push(t[i].clone());
            i += 1;
        }
    }
    let v = without(&v, own_module);
    let mut out = Vec::new();
    let path = ["std", ":", ":", "path", ":", ":", "Path"];
    let mut i = 0;
    while i < v.len() {
        if v.len() - i >= path.len() && v[i..i + path.len()].iter().eq(path.iter()) {
            out.push("Path".to_string());
            i += path.len();
        } else {
            out.push(v[i].clone());
            i += 1;
        }
    }
    without_trailing_commas(out)
}

fn without_trailing_commas(t: Vec<String>) -> Vec<String> {
    let mut dropped = vec![false; t.len()];
    let mut open: Vec<usize> = Vec::new();
    for (i, x) in t.iter().enumerate() {
        match x.as_str() {
            "(" | "[" | "{" => open.push(0),
            "," => {
                if let Some(commas) = open.last_mut() {
                    *commas += 1;
                }
            }
            ")" | "]" | "}" => {
                let commas = open.pop().unwrap_or(0);
                let not_a_one_tuple = x != ")" || commas >= 2;
                if i > 0 && t[i - 1] == "," && not_a_one_tuple {
                    dropped[i - 1] = true;
                }
            }
            _ => {}
        }
    }
    t.into_iter()
        .zip(dropped)
        .filter_map(|(x, gone)| (!gone).then_some(x))
        .collect()
}

pub fn key(item: &[String]) -> Option<String> {
    let mut at = 0;
    while item.get(at).map(String::as_str) == Some("#") {
        at = closing(item, at + 1) + 1;
    }
    let rest = &item[at..];
    match rest.first()?.as_str() {
        "fn" | "const" | "enum" | "struct" => Some(format!("{} {}", rest[0], rest.get(1)?)),
        "impl" => {
            let header_end = rest.iter().position(|x| x == "{").unwrap_or(rest.len());
            let header = &rest[..header_end];
            let target = match header.iter().position(|x| x == "for") {
                Some(f) => header.get(f + 1)?,
                None => {
                    let generics = if header.get(1).map(String::as_str) == Some("<") {
                        header.iter().position(|x| x == ">")? + 1
                    } else {
                        1
                    };
                    header.get(generics)?
                }
            };
            Some(format!("impl {target}"))
        }
        _ => None,
    }
}
