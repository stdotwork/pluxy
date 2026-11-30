use pluxy_program::Error;
use pluxy_transactions::yaml::{self, Yamls};
use serde_json::Value;

#[derive(Clone, Copy)]
pub struct Product(pub &'static str);

impl Product {
    pub fn parse(&self, bytes: Option<&[u8]>) -> Result<Value, Error> {
        yaml::parse(bytes, self.0)
    }

    pub fn edit(
        &self,
        bytes: Option<&[u8]>,
        current: &Value,
        want: &Value,
    ) -> Result<Vec<u8>, Error> {
        yaml::edit(bytes, current, want, self.0)
    }

    pub fn leaves(&self, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
        yaml::leaves(bytes, self.0)
    }

    pub fn merge(&self) -> Yamls {
        Yamls(self.0)
    }
}
