//! States how this platform protects the stored device keys (#61). It reports
//! what the code does today, so the App never claims more than that.
use serde::Serialize;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum KeyStore {
    AppleKeychain,
    AndroidKeystore,
    WindowsCredentialManager,
    SecretService,
}
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct KeyProtection {
    pub store: KeyStore,
    /// The stored keys can only be opened by a key that never leaves a
    /// security chip. `None`: the platform decides and the App has not checked.
    pub hardware: Option<bool>,
    /// Unlocking asks for a fingerprint, face or system password.
    pub user_presence: bool,
}

pub fn key_protection() -> KeyProtection {
    let (store, hardware) = if cfg!(target_os = "macos") {
        (KeyStore::AppleKeychain, Some(false))
    } else if cfg!(target_os = "ios") {
        // iOS guards its Keychain with the phone's own security chip, but the
        // App asks for no key of its own there.
        (KeyStore::AppleKeychain, None)
    } else if cfg!(target_os = "android") {
        // The wrapping key lives in Android Keystore, which uses a TEE or
        // StrongBox on most phones but may fall back to software.
        (KeyStore::AndroidKeystore, None)
    } else if cfg!(windows) {
        (KeyStore::WindowsCredentialManager, Some(false))
    } else {
        (KeyStore::SecretService, Some(false))
    };
    KeyProtection {
        store,
        hardware,
        user_presence: false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn reports_no_protection_the_vault_does_not_provide() {
        let protection = key_protection();
        assert_ne!(protection.hardware, Some(true));
        assert!(!protection.user_presence);
        let store = if cfg!(target_os = "macos") {
            "appleKeychain"
        } else if cfg!(windows) {
            "windowsCredentialManager"
        } else {
            "secretService"
        };
        assert_eq!(
            serde_json::to_value(protection).unwrap(),
            serde_json::json!({ "store": store, "hardware": false, "userPresence": false })
        );
    }
}
