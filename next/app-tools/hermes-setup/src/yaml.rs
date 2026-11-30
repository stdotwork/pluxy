use pluxy_program::Error;
use pluxy_transactions::{yaml, Merge};
use serde_json::Value;

const PRODUCT: &str = "Hermes Agent";

pub fn parse(bytes: Option<&[u8]>) -> Result<Value, Error> {
    yaml::parse(bytes, PRODUCT)
}

pub fn edit(bytes: Option<&[u8]>, current: &Value, want: &Value) -> Result<Vec<u8>, Error> {
    yaml::edit(bytes, current, want, PRODUCT)
}

pub fn leaves(bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    yaml::leaves(bytes, PRODUCT)
}

pub struct Yamls;

impl Merge for Yamls {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        yaml::Yamls(PRODUCT).merge(target, original, applied, current)
    }
}
