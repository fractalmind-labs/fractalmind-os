// Patches made in a throwaway copy by this computer's envd (#164). The App
// names the clone, commit and paths a person confirmed; envd only reads the
// clone. No command here can push, merge or write to it.
use serde::Deserialize;
use std::{
    path::{Path, PathBuf},
    process::Command,
    time::Duration,
};
use tauri::{AppHandle, Manager, WebviewWindow};

#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct RepairRequest {
    repository: String,
    clone: String,
    base: String,
    paths: Vec<String>,
    kind: String,
}

pub fn copies(user_home: &Path) -> PathBuf {
    user_home.join(".fractalmind").join("repairs")
}

/// envd gets PATH to find Git and nothing else: no credential, no key store.
fn envd_repair(envd: &Path, path: &str, args: &[String]) -> Result<String, String> {
    match super::agents::run(
        Command::new(envd)
            .arg("repair")
            .args(args)
            .env_clear()
            .env("PATH", path),
        Duration::from_secs(150),
    )? {
        (true, text) => Ok(text),
        (false, text) => {
            let why: String = text
                .lines()
                .last()
                .unwrap_or("")
                .chars()
                .filter(|c| !c.is_control())
                .take(200)
                .collect();
            Err(format!("RepairFailed: {why}"))
        }
    }
}

pub fn make(
    envd: &Path,
    user_home: &Path,
    path: &str,
    r: &RepairRequest,
) -> Result<String, String> {
    let clone = match r.clone.strip_prefix("~/") {
        Some(rest) => user_home.join(rest),
        None => PathBuf::from(&r.clone),
    };
    // A comma separates paths on envd's command line.
    if !clone.is_absolute() || r.paths.is_empty() || r.paths.iter().any(|p| p.contains(',')) {
        return Err("InvalidRepair".into());
    }
    envd_repair(
        envd,
        path,
        &[
            "make".into(),
            "-repo".into(),
            r.repository.clone(),
            "-clone".into(),
            clone.to_string_lossy().into(),
            "-copies".into(),
            copies(user_home).to_string_lossy().into(),
            "-base".into(),
            r.base.clone(),
            "-paths".into(),
            r.paths.join(","),
            "-type".into(),
            r.kind.clone(),
        ],
    )
}
pub fn show(
    envd: &Path,
    user_home: &Path,
    path: &str,
    copy: &str,
    patch: bool,
) -> Result<String, String> {
    let mut args = vec![
        "show".into(),
        "-copies".into(),
        copies(user_home).to_string_lossy().into(),
        "-copy".into(),
        copy.to_string(),
    ];
    if patch {
        args.push("-patch".into());
    }
    envd_repair(envd, path, &args)
}
/// envd refuses when the copy holds anything it did not make.
pub fn clean(
    envd: &Path,
    user_home: &Path,
    path: &str,
    copy: &str,
    hash: &str,
) -> Result<(), String> {
    envd_repair(
        envd,
        path,
        &[
            "clean".into(),
            "-copies".into(),
            copies(user_home).to_string_lossy().into(),
            "-copy".into(),
            copy.to_string(),
            "-patch-hash".into(),
            hash.to_string(),
        ],
    )
    .map(|_| ())
}

fn place(app: &AppHandle) -> Result<(PathBuf, PathBuf, String), String> {
    let home = app.path().home_dir().map_err(|_| "HomeUnavailable")?;
    let envd = super::local_host::bundled_envd().ok_or("EnvdUnavailable")?;
    let path = super::local_host::service_path(&home);
    Ok((envd, home, path))
}
async fn blocking<T: Send + 'static>(
    f: impl FnOnce() -> Result<T, String> + Send + 'static,
) -> Result<T, String> {
    tauri::async_runtime::spawn_blocking(f)
        .await
        .map_err(|_| "RepairFailed".to_string())?
}
#[tauri::command]
pub async fn fm_repair_make(
    window: WebviewWindow,
    app: AppHandle,
    request: RepairRequest,
) -> Result<String, String> {
    super::main_window(&window)?;
    blocking(move || {
        let (envd, home, path) = place(&app)?;
        make(&envd, &home, &path, &request)
    })
    .await
}
#[tauri::command]
pub async fn fm_repair_show(
    window: WebviewWindow,
    app: AppHandle,
    copy: String,
    patch: bool,
) -> Result<String, String> {
    super::main_window(&window)?;
    blocking(move || {
        let (envd, home, path) = place(&app)?;
        show(&envd, &home, &path, &copy, patch)
    })
    .await
}
#[tauri::command]
pub async fn fm_repair_clean(
    window: WebviewWindow,
    app: AppHandle,
    copy: String,
    patch_hash: String,
) -> Result<(), String> {
    super::main_window(&window)?;
    blocking(move || {
        let (envd, home, path) = place(&app)?;
        clean(&envd, &home, &path, &copy, &patch_hash)
    })
    .await
}

#[cfg(all(test, unix))]
mod tests {
    use super::*;
    use std::os::unix::fs::PermissionsExt;

    #[test]
    fn passes_the_confirmed_scope_and_no_environment() {
        let dir = std::env::temp_dir().join(format!("fm-repair-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let envd = dir.join("envd");
        std::fs::write(&envd, "#!/bin/sh\nif [ \"$2\" = clean ]; then echo 'kept: not made here' >&2; exit 1; fi\necho \"$* token=${FM_REPAIR_SECRET:-none}\"\n").unwrap();
        std::fs::set_permissions(&envd, std::fs::Permissions::from_mode(0o755)).unwrap();
        std::env::set_var("FM_REPAIR_SECRET", "x");
        let mut r = RepairRequest {
            repository: "acme/web".into(),
            clone: "~/code/web".into(),
            base: "a".repeat(40),
            paths: vec!["a b.go".into(), "pkg".into()],
            kind: "go-format".into(),
        };
        let path = "/usr/bin:/bin";
        let out = make(&envd, &dir, path, &r).unwrap();
        let d = dir.to_string_lossy();
        assert_eq!(
            out.trim(),
            format!("repair make -repo acme/web -clone {d}/code/web -copies {d}/.fractalmind/repairs -base {} -paths a b.go,pkg -type go-format token=none", "a".repeat(40))
        );
        assert!(show(&envd, &dir, path, "local-1", true)
            .unwrap()
            .contains("-copy local-1 -patch"));
        assert_eq!(
            clean(&envd, &dir, path, "local-1", "").unwrap_err(),
            "RepairFailed: kept: not made here"
        );
        r.clone = "relative".into();
        assert!(make(&envd, &dir, path, &r).is_err());
        r.clone = "/x".into();
        r.paths = vec!["a,b".into()];
        assert!(make(&envd, &dir, path, &r).is_err());
        std::fs::remove_dir_all(&dir).unwrap();
    }
}
