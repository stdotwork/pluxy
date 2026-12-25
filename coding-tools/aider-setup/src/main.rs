mod aider;

use aider::Settings;
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::yaml::Product;
use pluxy_setup::{check_base_url, check_key, one_target, pinned_read, Base};
use pluxy_transactions::{backup_call, data_dir, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};

const YAML: Product = Product("Aider");

const SET: &str = "aider";
const CONFIG: &str = ".aider.conf.yml";
const CHANGED: &str = "the configuration file";
const TARGETS: &str = "targets holds Aider's config file";
const MODEL_MAX: usize = 240;

struct Aider;

fn selection(input: &Value) -> Result<Selection, Error> {
    match input.get("targets") {
        None => Ok(Selection::File(
            Base::from(std::env::var_os("HOME")).home()?.join(CONFIG),
        )),
        Some(_) => one_target(input, TARGETS, Selection::from_json),
    }
}

fn config_of(bytes: Option<&[u8]>, base_url: Option<&str>) -> Value {
    aider::read_back(bytes, base_url)
        .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

fn settings(input: &Value, key: &str) -> Result<Settings, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    check_base_url(base)?;
    check_key(key)?;
    let model = input["model"].as_str().unwrap_or_default();
    if model.is_empty()
        || model.chars().count() > MODEL_MAX
        || model.chars().any(|c| c.is_whitespace() || c.is_control())
    {
        return Err(Error::invalid_request(format!(
            "model is a model ID of 1 to {MODEL_MAX} characters, without spaces"
        )));
    }
    Ok(Settings {
        base_url: aider::base_url_of(base),
        key: Secret::new(key),
        model: model.to_string(),
    })
}

fn recipe() -> Value {
    json!({"client": "Aider", "kind": "terminal", "program": "aider", "args": []})
}

impl Handler for Aider {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| YAML.leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sel = selection(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, bytes) = pinned_read(CHANGED, || {
                    let v = tx.preview(SET, std::slice::from_ref(&sel), &YAML.merge())?;
                    let (_, b) = Target::resolve(&sel)?.read_now()?;
                    Ok((v, b))
                })?;
                v["config"] = config_of(bytes.as_deref(), input["base_url"].as_str());
                Ok(v)
            }
            "apply" => {
                let pin = one_target(input, TARGETS, Pin::from_json)?;
                let key = input["key"]
                    .as_str()
                    .and_then(|r| call.secrets.get(r))
                    .and_then(Value::as_str)
                    .ok_or_else(|| {
                        Error::invalid_request("key names no secret the app delivered")
                    })?;
                let s = settings(input, key)?;
                Transactions::new(call, data_dir()?).apply(
                    SET,
                    &[pin],
                    &|_, _, before| aider::apply(before, &s).map(Some),
                    &YAML.merge(),
                    &mut |_| {},
                )
            }
            "clear" => {
                let pin = one_target(input, TARGETS, Pin::from_json)?;
                if let Ok((_, b)) = Target::place(&pin).and_then(|t| t.read_now()) {
                    aider::check(&YAML.parse(b.as_deref())?)?;
                }
                Transactions::new(call, data_dir()?).clear(SET, &[pin], &YAML.merge(), &mut |_| {})
            }
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &[one_target(input, TARGETS, Pin::from_json)?],
                &mut |_| {},
            ),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => Ok(recipe()),
            op => Err(Error::unsupported(format!("no operation {op}"))),
        }
    }

    fn reconcile(&self, call: &Call, _unknown: &[Value], journals: &[Value]) -> Result<(), Error> {
        Transactions::new(call, data_dir()?)
            .reconcile(journals)
            .map(|_| ())
    }
}

#[cfg(test)]
#[path = "aider_tests.rs"]
mod aider_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(Aider) {
        eprintln!("aider-setup: {e}");
        std::process::exit(1);
    }
}
