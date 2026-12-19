pub fn merged(
    root: &std::path::Path,
    target: &str,
    overlay: Option<&str>,
) -> Result<(serde_json::Value, Vec<std::path::PathBuf>), Box<dyn std::error::Error>> {
    let (mut config, files) = tauri_utils::config::parse::read_from(
        tauri_utils::platform::Target::from_triple(target),
        root,
    )?;
    if let Some(overlay) = overlay {
        json_patch::merge(&mut config, &serde_json::from_str(overlay)?);
    }
    Ok((config, files))
}

#[allow(dead_code)]
pub fn check_current(
    snapshot: &serde_json::Value,
    root: &std::path::Path,
    target: &str,
    overlay: Option<&str>,
) -> Result<(), String> {
    let (current, _) =
        merged(root, target, overlay).map_err(|e| format!("source Tauri config: {e}"))?;
    if &current != snapshot {
        return Err(format!(
            "Tauri config snapshot differs from the config files in {}: the build is stale",
            root.display()
        ));
    }
    Ok(())
}
