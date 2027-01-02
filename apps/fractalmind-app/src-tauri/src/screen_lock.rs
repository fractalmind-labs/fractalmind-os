//! Tells the App when the person leaves: the screen locks, the screen saver
//! starts, another user takes over the screen, or the computer goes to sleep.
//! macOS and Windows announce these; elsewhere the idle timeout still applies.
use tauri::WebviewWindow;

pub fn watch(window: &WebviewWindow, left: impl Fn() + Send + Sync + 'static) {
    #[cfg(target_os = "macos")]
    {
        let _ = window;
        macos::watch(Box::new(left));
    }
    #[cfg(windows)]
    windows::watch(window, Box::new(left));
    #[cfg(not(any(target_os = "macos", windows)))]
    let _ = (window, left);
}

#[cfg(target_os = "macos")]
mod macos {
    use objc2::{define_class, msg_send, rc::Retained, sel, AnyThread, DefinedClass};
    use objc2_app_kit::{
        NSWorkspace, NSWorkspaceSessionDidResignActiveNotification,
        NSWorkspaceWillSleepNotification,
    };
    use objc2_foundation::{
        ns_string, NSDistributedNotificationCenter, NSNotification,
        NSNotificationSuspensionBehavior, NSObject,
    };

    type Left = Box<dyn Fn() + Send + Sync>;
    define_class!(
        // SAFETY: NSObject has no subclassing requirements; no Drop.
        #[unsafe(super(NSObject))]
        #[name = "FractalMindScreenLockObserver"]
        #[ivars = Left]
        struct Observer;
        impl Observer {
            #[unsafe(method(left:))]
            fn left(&self, _notification: &NSNotification) {
                (self.ivars())();
            }
        }
    );
    pub(super) fn watch(left: Left) {
        let this = Observer::alloc().set_ivars(left);
        // SAFETY: NSObject's plain initializer.
        let observer: Retained<Observer> = unsafe { msg_send![super(this), init] };
        // SAFETY: the selector exists with this signature, and the observer is
        // kept for the life of the process below.
        unsafe {
            let screen = NSDistributedNotificationCenter::defaultCenter();
            for name in [
                ns_string!("com.apple.screenIsLocked"),
                ns_string!("com.apple.screensaver.didstart"),
            ] {
                // The App is usually in the background when the screen locks;
                // other behaviors would hold the notice until it is active.
                screen.addObserver_selector_name_object_suspensionBehavior(
                    &observer,
                    sel!(left:),
                    Some(name),
                    None,
                    NSNotificationSuspensionBehavior::DeliverImmediately,
                );
            }
            let workspace = NSWorkspace::sharedWorkspace().notificationCenter();
            for name in [
                NSWorkspaceSessionDidResignActiveNotification,
                NSWorkspaceWillSleepNotification,
            ] {
                workspace.addObserver_selector_name_object(
                    &observer,
                    sel!(left:),
                    Some(name),
                    None,
                );
            }
        }
        std::mem::forget(observer);
    }
}

#[cfg(windows)]
mod windows {
    use tauri::WebviewWindow;
    use windows_sys::Win32::{
        Foundation::{HWND, LPARAM, LRESULT, WPARAM},
        System::RemoteDesktop::{WTSRegisterSessionNotification, NOTIFY_FOR_THIS_SESSION},
        UI::{
            Shell::{DefSubclassProc, SetWindowSubclass},
            WindowsAndMessaging::{
                PBT_APMSUSPEND, WM_POWERBROADCAST, WM_WTSSESSION_CHANGE, WTS_CONSOLE_DISCONNECT,
                WTS_REMOTE_DISCONNECT, WTS_SESSION_LOCK, WTS_SESSION_LOGOFF,
            },
        },
    };

    type Left = Box<dyn Fn() + Send + Sync>;
    unsafe extern "system" fn messages(
        window: HWND,
        message: u32,
        event: WPARAM,
        data: LPARAM,
        _id: usize,
        left: usize,
    ) -> LRESULT {
        let gone = match message {
            WM_WTSSESSION_CHANGE => [
                WTS_SESSION_LOCK,
                WTS_SESSION_LOGOFF,
                WTS_CONSOLE_DISCONNECT,
                WTS_REMOTE_DISCONNECT,
            ]
            .contains(&(event as u32)),
            WM_POWERBROADCAST => event as u32 == PBT_APMSUSPEND,
            _ => false,
        };
        if gone {
            // SAFETY: `left` is the leaked Left that `watch` passed in.
            (*(left as *const Left))();
        }
        DefSubclassProc(window, message, event, data)
    }
    pub(super) fn watch(window: &WebviewWindow, left: Left) {
        let Ok(handle) = window.hwnd() else { return };
        let handle = handle.0 as HWND;
        // Kept for the life of the process: the window procedure reads it.
        let left = Box::into_raw(Box::new(left)) as usize;
        // SAFETY: called on the window's own thread during setup.
        unsafe {
            if SetWindowSubclass(handle, Some(messages), 0x464d, left) != 0 {
                WTSRegisterSessionNotification(handle, NOTIFY_FOR_THIS_SESSION);
            }
        }
    }
}
