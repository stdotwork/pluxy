pub(crate) const MAX_LOG_LINE: usize = 8 << 10;

pub(crate) struct LineSplitter {
    line: Vec<u8>,
    skipping: bool,
}

impl LineSplitter {
    pub(crate) fn new() -> LineSplitter {
        LineSplitter {
            line: Vec::new(),
            skipping: false,
        }
    }

    pub(crate) fn push(&mut self, chunk: &[u8], mut on_line: impl FnMut(&str)) {
        for &b in chunk {
            if b == b'\n' {
                if !self.skipping {
                    on_line(&String::from_utf8_lossy(&self.line));
                }
                self.line.clear();
                self.skipping = false;
            } else if !self.skipping {
                self.line.push(b);
                if self.line.len() > MAX_LOG_LINE {
                    on_line(&format!(
                        "(a line longer than {MAX_LOG_LINE} bytes, not logged)"
                    ));
                    self.line.clear();
                    self.skipping = true;
                }
            }
        }
    }

    pub(crate) fn finish(&mut self, mut on_line: impl FnMut(&str)) {
        if !self.line.is_empty() && !self.skipping {
            on_line(&String::from_utf8_lossy(&self.line));
        }
        self.line.clear();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn lines(chunks: &[&[u8]]) -> Vec<String> {
        let mut out = Vec::new();
        let mut s = LineSplitter::new();
        for c in chunks {
            s.push(c, |l| out.push(l.to_string()));
        }
        s.finish(|l| out.push(l.to_string()));
        out
    }

    #[test]
    fn lines_join_across_chunks_and_the_last_needs_no_newline() {
        assert_eq!(lines(&[b"ab", b"c\nd", b"e\nf"]), ["abc", "de", "f"]);
    }

    #[test]
    fn a_line_over_the_limit_is_dropped_whole_and_the_next_one_is_read() {
        let long = vec![b'x'; MAX_LOG_LINE * 3];
        let got = lines(&[&long, b"still long\nnext\n"]);
        assert_eq!(
            got,
            [
                format!("(a line longer than {MAX_LOG_LINE} bytes, not logged)"),
                "next".to_string()
            ]
        );
    }
}
