//! Holds one session's device keys away from swap files and crash dumps.
//! Everything here is best effort: an OS that refuses still gets a working
//! session, whose keys are zeroized when it ends.
use std::{
    alloc::{alloc_zeroed, dealloc, handle_alloc_error, Layout},
    ops::Deref,
    ptr::NonNull,
    slice,
};
use zeroize::Zeroize;

/// At least one page on every supported platform (Apple silicon uses 16 KiB).
/// Locking works on whole pages and does not nest, so each session owns its
/// pages and ending one never unlocks another.
const PAGES: usize = 16 * 1024;

pub(super) struct LockedBytes {
    start: NonNull<u8>,
    len: usize,
}
// The allocation is owned, never aliased, and only read through &self.
unsafe impl Send for LockedBytes {}
unsafe impl Sync for LockedBytes {}

impl LockedBytes {
    const LAYOUT: Layout = match Layout::from_size_align(PAGES, PAGES) {
        Ok(layout) => layout,
        Err(_) => panic!("page layout"),
    };
    pub(super) fn new(bytes: &[u8]) -> Self {
        assert!(bytes.len() <= PAGES, "session keys fit one page");
        // SAFETY: the layout is non-zero; the copy stays inside the allocation.
        unsafe {
            let Some(start) = NonNull::new(alloc_zeroed(Self::LAYOUT)) else {
                handle_alloc_error(Self::LAYOUT)
            };
            // Lock before the keys arrive, so they never touch a swappable page.
            lock(start.as_ptr());
            start
                .as_ptr()
                .copy_from_nonoverlapping(bytes.as_ptr(), bytes.len());
            Self {
                start,
                len: bytes.len(),
            }
        }
    }
}
impl Deref for LockedBytes {
    type Target = [u8];
    fn deref(&self) -> &[u8] {
        // SAFETY: `len` initialized bytes were written in `new`.
        unsafe { slice::from_raw_parts(self.start.as_ptr(), self.len) }
    }
}
impl Drop for LockedBytes {
    fn drop(&mut self) {
        // SAFETY: exclusive access; allocated in `new` with the same layout.
        unsafe {
            slice::from_raw_parts_mut(self.start.as_ptr(), self.len).zeroize();
            unlock(self.start.as_ptr());
            dealloc(self.start.as_ptr(), Self::LAYOUT);
        }
    }
}

#[cfg(unix)]
unsafe fn lock(start: *mut u8) {
    libc::mlock(start.cast(), PAGES);
    #[cfg(any(target_os = "linux", target_os = "android"))]
    libc::madvise(start.cast(), PAGES, libc::MADV_DONTDUMP);
}
#[cfg(unix)]
unsafe fn unlock(start: *mut u8) {
    #[cfg(any(target_os = "linux", target_os = "android"))]
    libc::madvise(start.cast(), PAGES, libc::MADV_DODUMP);
    libc::munlock(start.cast(), PAGES);
}
#[cfg(windows)]
unsafe fn lock(start: *mut u8) {
    windows_sys::Win32::System::Memory::VirtualLock(start.cast(), PAGES);
}
#[cfg(windows)]
unsafe fn unlock(start: *mut u8) {
    windows_sys::Win32::System::Memory::VirtualUnlock(start.cast(), PAGES);
}

/// Stops this process from leaving its memory in a crash dump. Call it before
/// any key is read. Programs the App starts can still raise their own limit.
pub fn disable_crash_dumps() -> bool {
    #[cfg(unix)]
    // SAFETY: plain libc calls on a local, initialized struct.
    unsafe {
        let mut limit: libc::rlimit = std::mem::zeroed();
        if libc::getrlimit(libc::RLIMIT_CORE, &mut limit) != 0 {
            return false;
        }
        limit.rlim_cur = 0;
        if libc::setrlimit(libc::RLIMIT_CORE, &limit) != 0 {
            return false;
        }
        // Linux ignores the limit when a crash handler is piped the dump. A
        // non-dumpable process is skipped there, and other processes of the
        // same user cannot attach to it.
        #[cfg(target_os = "linux")]
        if libc::prctl(libc::PR_SET_DUMPABLE, 0, 0, 0, 0) != 0 {
            return false;
        }
        true
    }
    #[cfg(windows)]
    // SAFETY: sets a process-wide flag; no pointers.
    unsafe {
        use windows_sys::Win32::System::Diagnostics::Debug::{
            GetErrorMode, SetErrorMode, SEM_NOGPFAULTERRORBOX,
        };
        // Without the fault dialog, Windows Error Reporting writes no dump.
        SetErrorMode(GetErrorMode() | SEM_NOGPFAULTERRORBOX);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn locked_bytes_hold_exactly_what_they_were_given() {
        let keys: Vec<u8> = (0..68).collect();
        let first = LockedBytes::new(&keys);
        let second = LockedBytes::new(&[9; 68]);
        assert_eq!(&*first, keys.as_slice());
        // Each session has its own pages.
        assert_ne!(first.start, second.start);
        assert_eq!(first.start.as_ptr() as usize % PAGES, 0);
        drop(second);
        assert_eq!(&*first, keys.as_slice());
    }
    #[cfg(target_os = "linux")]
    #[test]
    fn a_session_page_is_locked_and_left_out_of_dumps() {
        let keys = LockedBytes::new(&[7; 68]);
        let address = keys.start.as_ptr() as usize;
        let maps = std::fs::read_to_string("/proc/self/smaps").unwrap();
        let mut inside = false;
        let flags = maps
            .lines()
            .find_map(|line| {
                let range = line
                    .split_once(' ')
                    .and_then(|(head, _)| head.split_once('-'))
                    .and_then(|(from, to)| {
                        Some((
                            usize::from_str_radix(from, 16).ok()?,
                            usize::from_str_radix(to, 16).ok()?,
                        ))
                    });
                if let Some((from, to)) = range {
                    inside = (from..to).contains(&address);
                }
                (inside && line.starts_with("VmFlags:")).then(|| line.to_owned())
            })
            .unwrap();
        // dd: not in core dumps; lo: locked in memory.
        assert!(flags.contains(" dd"), "{flags}");
        assert!(flags.contains(" lo"), "{flags}");
    }
    #[test]
    fn crash_dumps_can_be_turned_off_more_than_once() {
        assert!(disable_crash_dumps());
        assert!(disable_crash_dumps());
    }
}
