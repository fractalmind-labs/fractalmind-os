//! Requests sent to an agent-manager Agent, and the receipts it writes back
//! (#153). Both live in the Agent's Home, the one place every sender shares:
//! a cleared App cache or a second click finds the earlier request and does
//! not send it again. A receipt is the Agent's own claim, never proof.
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::{
    fs,
    io::{Read, Seek, SeekFrom, Write},
    path::{Component, Path, PathBuf},
    time::{SystemTime, UNIX_EPOCH},
};

const REQUESTS: &str = ".fractalmind/requests";
const RECEIPTS: &str = ".fractalmind/receipts.jsonl";
const HANDOFFS: &str = ".fractalmind/handoffs";
const EXPERIENCE: &str = ".fractalmind/experience";
const REPORTS: &str = ".fractalmind/reports";
pub const MAX_HANDOFF_BYTES: usize = 64 * 1024;
const MAX_REPORT_BYTES: u64 = 32 * 1024;
const MAX_RECEIPT_BYTES: u64 = 512 * 1024;
const MAX_LINES: usize = 1000;
const MAX_REQUESTS: usize = 500;
const MAX_FILES: usize = 32;

#[derive(Deserialize, Serialize, Clone, Debug, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct RequestInfo {
    pub id: String,
    /// goal | stop | instruction
    pub kind: String,
    pub okr_id: String,
    pub agreement_version: String,
    /// The start of an added instruction, to tell several apart.
    #[serde(default)]
    pub summary: String,
}
#[derive(Serialize, Deserialize, Clone, Debug, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SentRequest {
    #[serde(flatten)]
    pub request: RequestInfo,
    pub sent_at_ms: u64,
    /// null while sending, and after a crash during it: the outcome is unknown.
    pub notified: Option<bool>,
}
#[derive(Serialize, Debug)]
pub struct Receipt {
    /// Position in the append-only file.
    pub line: u64,
    pub value: Value,
    /// For each listed file, whether it exists inside the Home.
    pub present: Vec<bool>,
}
#[derive(Debug, PartialEq)]
pub enum Claim {
    New,
    /// This request was sent before; here is what is known about it.
    Earlier(SentRequest),
}

pub fn valid(r: &RequestInfo) -> bool {
    let hex = |s: &str, n: usize| {
        s.len() == n && s.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
    };
    hex(&r.id, 32)
        && matches!(r.kind.as_str(), "goal" | "stop" | "instruction")
        && r.okr_id.strip_prefix("0x").is_some_and(|s| hex(s, 64))
        && !r.agreement_version.is_empty()
        && r.agreement_version.len() <= 20
        && r.agreement_version.bytes().all(|b| b.is_ascii_digit())
        && r.summary.len() <= 800
}
pub fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}
fn path_of(home: &Path, id: &str) -> PathBuf {
    home.join(REQUESTS).join(format!("{id}.json"))
}
fn read_request(path: &Path) -> Option<SentRequest> {
    let meta = fs::symlink_metadata(path).ok()?;
    if !meta.is_file() || meta.len() > 4096 {
        return None;
    }
    serde_json::from_str(&fs::read_to_string(path).ok()?).ok()
}

/// Claims a request ID. Creating the file is atomic, so of two simultaneous
/// senders exactly one gets `New`.
pub fn claim(home: &Path, request: &RequestInfo) -> Result<Claim, String> {
    if !valid(request) {
        return Err("InvalidRequest".into());
    }
    fs::create_dir_all(home.join(REQUESTS)).map_err(|_| "DeliveryFailed")?;
    let path = path_of(home, &request.id);
    let sent = SentRequest {
        request: request.clone(),
        sent_at_ms: now_ms(),
        notified: None,
    };
    match fs::OpenOptions::new().write(true).create_new(true).open(&path) {
        Ok(mut file) => {
            let body = serde_json::to_vec(&sent).map_err(|_| "DeliveryFailed")?;
            if file.write_all(&body).and_then(|_| file.sync_all()).is_err() {
                // Nothing was sent, so the ID stays free.
                let _ = fs::remove_file(&path);
                return Err("DeliveryFailed".into());
            }
            Ok(Claim::New)
        }
        Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {
            let earlier = read_request(&path).unwrap_or(sent);
            if earlier.request != *request {
                return Err("RequestMismatch".into());
            }
            Ok(Claim::Earlier(earlier))
        }
        Err(_) => Err("DeliveryFailed".into()),
    }
}
/// Records whether agent-manager accepted the request for the session.
pub fn settle(home: &Path, id: &str, notified: bool) {
    let path = path_of(home, id);
    if let Some(mut sent) = read_request(&path) {
        // Once the session got it, a later failed reminder does not undo that.
        sent.notified = Some(notified || sent.notified == Some(true));
        if let Ok(body) = serde_json::to_vec(&sent) {
            let tmp = path.with_extension(format!("{}.tmp", std::process::id()));
            if fs::write(&tmp, body).is_ok() && fs::rename(&tmp, &path).is_err() {
                let _ = fs::remove_file(&tmp);
            }
        }
    }
}

fn inside(home: &Path, listed: &str) -> bool {
    let relative = Path::new(listed);
    if listed.is_empty()
        || relative
            .components()
            .any(|c| !matches!(c, Component::Normal(_) | Component::CurDir))
    {
        return false;
    }
    match (home.canonicalize(), home.join(relative).canonicalize()) {
        (Ok(root), Ok(file)) => file.starts_with(&root) && file.is_file(),
        _ => false,
    }
}

/// The Agent's receipt lines, oldest first; lines that are not JSON objects
/// are skipped. Only the end of a very long file is read.
pub fn receipts(home: &Path) -> Vec<Receipt> {
    let path = home.join(RECEIPTS);
    let Ok(mut file) = fs::File::open(&path) else {
        return Vec::new();
    };
    let len = match file.metadata() {
        Ok(m) if m.is_file() => m.len(),
        _ => return Vec::new(),
    };
    let start = len.saturating_sub(MAX_RECEIPT_BYTES);
    let mut bytes = Vec::new();
    if file.seek(SeekFrom::Start(start)).is_err()
        || file.take(MAX_RECEIPT_BYTES).read_to_end(&mut bytes).is_err()
    {
        return Vec::new();
    }
    let text = String::from_utf8_lossy(&bytes);
    let mut lines: Vec<(u64, &str)> = Vec::new();
    let mut offset = start;
    for (i, line) in text.split('\n').enumerate() {
        // The first line of a cut file is incomplete.
        if !(i == 0 && start > 0) {
            lines.push((offset, line));
        }
        offset += line.len() as u64 + 1;
    }
    let skip = lines.len().saturating_sub(MAX_LINES);
    lines
        .into_iter()
        .skip(skip)
        .filter(|(_, l)| l.len() <= 16_384)
        .filter_map(|(at, l)| {
            let value: Value = serde_json::from_str(l.trim()).ok()?;
            value.as_object()?;
            let present = value
                .get("files")
                .and_then(Value::as_array)
                .map(|files| {
                    files
                        .iter()
                        .take(MAX_FILES)
                        .map(|f| f.as_str().is_some_and(|f| inside(home, f)))
                        .collect()
                })
                .unwrap_or_default();
            Some(Receipt {
                line: at,
                value,
                present,
            })
        })
        .collect()
}
pub fn requests(home: &Path) -> Vec<SentRequest> {
    let mut out: Vec<SentRequest> = fs::read_dir(home.join(REQUESTS))
        .map(|entries| {
            entries
                .flatten()
                .filter(|e| e.path().extension().is_some_and(|x| x == "json"))
                .filter_map(|e| read_request(&e.path()))
                .filter(|r| valid(&r.request))
                .collect()
        })
        .unwrap_or_default();
    out.sort_by(|a, b| (a.sent_at_ms, &a.request.id).cmp(&(b.sent_at_ms, &b.request.id)));
    let skip = out.len().saturating_sub(MAX_REQUESTS);
    out.split_off(skip)
}
pub fn handoff_path(home: &Path, id: &str) -> PathBuf {
    home.join(HANDOFFS).join(format!("{id}.json"))
}
pub fn experience_path(home: &Path, id: &str) -> PathBuf {
    home.join(EXPERIENCE).join(format!("{id}.json"))
}
/// Keeps the work record a new Agent takes over, one per request. An existing
/// one is never changed, so what was handed over stays readable.
pub fn keep_handoff(home: &Path, request: &RequestInfo, body: &str) -> Result<PathBuf, String> {
    keep(home, request, body, HANDOFFS, "fractalmind.handoff.v1")
}
/// The confirmed methods sent along with a goal (#172), kept the same way.
pub fn keep_experience(home: &Path, request: &RequestInfo, body: &str) -> Result<PathBuf, String> {
    keep(home, request, body, EXPERIENCE, "fractalmind.experience.v1")
}
fn keep(home: &Path, request: &RequestInfo, body: &str, dir: &str, schema: &str) -> Result<PathBuf, String> {
    if !valid(request) || request.kind != "goal" || body.len() > MAX_HANDOFF_BYTES {
        return Err("InvalidDelivery".into());
    }
    let value: Value = serde_json::from_str(body).map_err(|_| "InvalidDelivery")?;
    if value.get("schema").and_then(Value::as_str) != Some(schema) {
        return Err("InvalidDelivery".into());
    }
    fs::create_dir_all(home.join(dir)).map_err(|_| "DeliveryFailed")?;
    let path = home.join(dir).join(format!("{}.json", request.id));
    match fs::OpenOptions::new().write(true).create_new(true).open(&path) {
        Ok(mut file) => {
            if file.write_all(body.as_bytes()).and_then(|_| file.sync_all()).is_err() {
                let _ = fs::remove_file(&path);
                return Err("DeliveryFailed".into());
            }
            Ok(path)
        }
        Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => Ok(path),
        Err(_) => Err("DeliveryFailed".into()),
    }
}
/// The records sent along with this Home's requests, newest request first.
fn kept(home: &Path, sent: &[SentRequest], path: fn(&Path, &str) -> PathBuf) -> Vec<(String, Value)> {
    sent.iter()
        .rev()
        .filter_map(|r| {
            let path = path(home, &r.request.id);
            let meta = fs::symlink_metadata(&path).ok()?;
            if !meta.is_file() || meta.len() > MAX_HANDOFF_BYTES as u64 {
                return None;
            }
            let value = serde_json::from_str(&fs::read_to_string(&path).ok()?).ok()?;
            Some((r.request.id.clone(), value))
        })
        .take(20)
        .collect()
}
pub fn handoffs(home: &Path, sent: &[SentRequest]) -> Vec<Value> {
    kept(home, sent, handoff_path).into_iter().map(|(_, v)| v).collect()
}
pub fn experience(home: &Path, sent: &[SentRequest]) -> Vec<Value> {
    kept(home, sent, experience_path)
        .into_iter()
        .map(|(request, record)| json!({"request": request, "record": record}))
        .collect()
}
/// Result files the Agent wrote for a request (#156), newest request first. The
/// text is returned as it is: its hash decides which version a person saw.
pub fn reports(home: &Path, sent: &[SentRequest]) -> Vec<Value> {
    sent.iter()
        .rev()
        .filter_map(|r| {
            let name = format!("{REPORTS}/{}.json", r.request.id);
            if !inside(home, &name) {
                return None;
            }
            let path = home.join(name);
            let meta = fs::symlink_metadata(&path).ok()?;
            if !meta.is_file() || meta.len() > MAX_REPORT_BYTES {
                return None;
            }
            Some(json!({"request": r.request.id, "body": fs::read_to_string(&path).ok()?}))
        })
        .take(20)
        .collect()
}
/// `running`: whether the Agent's session answers; null when unknown.
pub fn report(home: &Path, running: Option<bool>) -> Value {
    let sent = requests(home);
    json!({
        "checkedAtMs": now_ms(),
        "handoffs": handoffs(home, &sent),
        "reports": reports(home, &sent),
        "experience": experience(home, &sent),
        "sessionRunning": running,
        "requests": sent,
        "receipts": receipts(home),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn home(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("fm-receipts-{name}-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }
    fn request(id: char) -> RequestInfo {
        RequestInfo {
            id: id.to_string().repeat(32),
            kind: "goal".into(),
            okr_id: format!("0x{}", "1".repeat(64)),
            agreement_version: "2".into(),
            summary: String::new(),
        }
    }

    #[test]
    fn one_request_is_claimed_once_whoever_asks() {
        let dir = home("claim");
        let winners: usize = std::thread::scope(|s| {
            let threads: Vec<_> = (0..8)
                .map(|_| s.spawn(|| claim(&dir, &request('a')).unwrap() == Claim::New))
                .collect();
            threads.into_iter().map(|t| usize::from(t.join().unwrap())).sum()
        });
        assert_eq!(winners, 1);
        // Interrupted while sending: unknown, never free to send again.
        match claim(&dir, &request('a')).unwrap() {
            Claim::Earlier(e) => assert_eq!(e.notified, None),
            Claim::New => panic!("claimed twice"),
        }
        settle(&dir, &"a".repeat(32), true);
        settle(&dir, &"a".repeat(32), false);
        assert_eq!(requests(&dir)[0].notified, Some(true));
        // The same ID cannot stand for other work.
        let mut other = request('a');
        other.agreement_version = "3".into();
        assert_eq!(claim(&dir, &other).unwrap_err(), "RequestMismatch");
        let mut bad = request('a');
        bad.id = "../x".into();
        assert!(claim(&dir, &bad).is_err());
        fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn what_went_with_a_goal_stays_as_it_was_sent() {
        let dir = home("experience");
        claim(&dir, &request('a')).unwrap();
        let body = |n: u8| format!("{{\"schema\":\"fractalmind.experience.v1\",\"items\":[{n}]}}");
        // A handoff record is not experience, and an instruction carries none.
        assert!(keep_experience(&dir, &request('a'), "{\"schema\":\"fractalmind.handoff.v1\"}").is_err());
        let mut instruction = request('a');
        instruction.kind = "instruction".into();
        assert!(keep_experience(&dir, &instruction, &body(1)).is_err());
        keep_experience(&dir, &request('a'), &body(1)).unwrap();
        keep_experience(&dir, &request('a'), &body(2)).unwrap();
        let found = experience(&dir, &requests(&dir));
        assert_eq!(found.len(), 1);
        assert_eq!(found[0]["request"], "a".repeat(32));
        assert_eq!(found[0]["record"]["items"][0], 1);
        assert!(handoffs(&dir, &requests(&dir)).is_empty());
        fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn a_report_is_read_only_for_a_request_that_was_sent() {
        let dir = home("reports");
        claim(&dir, &request('a')).unwrap();
        claim(&dir, &request('b')).unwrap();
        fs::create_dir_all(dir.join(REPORTS)).unwrap();
        let file = |id: char| dir.join(REPORTS).join(format!("{}.json", id.to_string().repeat(32)));
        fs::write(file('a'), "{\"schema\":\"x\"}\n").unwrap();
        // Nobody asked for this one.
        fs::write(file('c'), "{}").unwrap();
        fs::write(file('b'), "x".repeat(MAX_REPORT_BYTES as usize + 1)).unwrap();
        let sent = requests(&dir);
        let found = reports(&dir, &sent);
        assert_eq!(found.len(), 1);
        assert_eq!(found[0]["request"], "a".repeat(32));
        assert_eq!(found[0]["body"], "{\"schema\":\"x\"}\n");
        #[cfg(unix)]
        {
            let secret = dir.with_extension("outside");
            fs::write(&secret, "{}").unwrap();
            fs::remove_file(file('b')).unwrap();
            std::os::unix::fs::symlink(&secret, file('b')).unwrap();
            assert_eq!(reports(&dir, &sent).len(), 1);
            fs::remove_file(&secret).unwrap();
        }
        fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn a_handoff_is_kept_once_per_request() {
        let dir = home("handoff");
        let body = |n: &str| format!("{{\"schema\":\"fractalmind.handoff.v1\",\"next\":[\"{n}\"]}}");
        assert!(keep_handoff(&dir, &request('a'), "{}").is_err());
        assert!(keep_handoff(&dir, &request('a'), &"x".repeat(MAX_HANDOFF_BYTES + 1)).is_err());
        keep_handoff(&dir, &request('a'), &body("one")).unwrap();
        keep_handoff(&dir, &request('a'), &body("two")).unwrap();
        claim(&dir, &request('a')).unwrap();
        let all = handoffs(&dir, &requests(&dir));
        assert_eq!(all.len(), 1);
        assert_eq!(all[0]["next"][0], "one");
        fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn receipts_survive_bad_lines_and_check_files_inside_the_home() {
        let dir = home("read");
        assert!(receipts(&dir).is_empty());
        fs::create_dir_all(dir.join(".fractalmind")).unwrap();
        fs::write(dir.join("report.md"), "x").unwrap();
        fs::write(
            dir.join(RECEIPTS),
            "{\"state\":\"accepted\"}\nnot json\n[1]\n{\"state\":\"done\",\"files\":[\"report.md\",\"gone.md\",\"../out\",\"/etc/hosts\",7]}\n{\"state\":",
        )
        .unwrap();
        let r = receipts(&dir);
        assert_eq!(r.len(), 2);
        assert_eq!(r[1].present, [true, false, false, false, false]);
        assert!(r[1].line > r[0].line);
        // A long file keeps its newest lines.
        let line = format!("{{\"note\":\"{}\"}}\n", "n".repeat(1000));
        fs::write(dir.join(RECEIPTS), line.repeat(900) + "{\"state\":\"last\"}\n").unwrap();
        let r = receipts(&dir);
        assert!(r.len() < 900 && r.last().unwrap().value["state"] == "last");
        fs::remove_dir_all(&dir).unwrap();
    }
}
