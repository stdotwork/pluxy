use pluxy_program::Error;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};

pub trait Images {
    fn are_the_pinned(&self, preview: &Value) -> bool;
}

impl Images for Option<Vec<u8>> {
    fn are_the_pinned(&self, preview: &Value) -> bool {
        preview["targets"][0]["sha256"] == json!(sha256_of(self.as_deref()))
    }
}

impl<const N: usize> Images for [Option<Vec<u8>>; N] {
    fn are_the_pinned(&self, preview: &Value) -> bool {
        (0..N).all(|i| preview["targets"][i]["sha256"] == json!(sha256_of(self[i].as_deref())))
    }
}

pub fn pinned_read<T: Images>(
    changed: &str,
    mut read: impl FnMut() -> Result<(Value, T), Error>,
) -> Result<(Value, T), Error> {
    for _ in 0..2 {
        let (preview, images) = read()?;
        if images.are_the_pinned(&preview) {
            return Ok((preview, images));
        }
    }
    Err(Error::unavailable(format!(
        "{changed} changed while it was read: read it again"
    )))
}

pub fn targets<T, const N: usize>(
    input: &Value,
    expected: &str,
    f: fn(&Value) -> Result<T, Error>,
) -> Result<[T; N], Error> {
    let list = input["targets"]
        .as_array()
        .filter(|l| l.len() == N)
        .ok_or_else(|| Error::invalid_request(expected))?;
    let items = list.iter().map(f).collect::<Result<Vec<T>, Error>>()?;
    items
        .try_into()
        .map_err(|_| Error::internal("a target list changed length"))
}

pub fn one_target<T>(
    input: &Value,
    expected: &str,
    f: fn(&Value) -> Result<T, Error>,
) -> Result<T, Error> {
    targets::<T, 1>(input, expected, f).map(|[t]| t)
}
