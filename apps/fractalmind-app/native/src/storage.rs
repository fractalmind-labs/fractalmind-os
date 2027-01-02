//! Credential entry selection is native and cannot be overridden by IPC.
//! Android binds each service to an explicit named Keystore-backed store;
//! it never uses keyring-core's global default or a sample/mock provider.

#[cfg(all(not(target_os = "android"), not(test)))]
pub(super) use ::keyring::{Entry, Error};

#[cfg(all(not(target_os = "android"), test))]
pub(super) use ::keyring::Error;
/// This crate's own unit tests never reach an OS credential store: entries
/// live in process memory, and one test can make a deletion fail.
#[cfg(all(not(target_os = "android"), test))]
pub(super) use memory::Entry;

#[cfg(all(not(target_os = "android"), test))]
pub(super) mod memory {
    use ::keyring::{Error, Result};
    use std::collections::{HashMap, HashSet};
    use std::sync::{Mutex, MutexGuard, OnceLock};

    type Key = (String, String);
    #[derive(Default)]
    struct Store {
        secrets: HashMap<Key, Vec<u8>>,
        undeletable: HashSet<Key>,
    }
    fn store() -> MutexGuard<'static, Store> {
        static STORE: OnceLock<Mutex<Store>> = OnceLock::new();
        STORE
            .get_or_init(Default::default)
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner())
    }
    fn denied() -> Error {
        Error::NoStorageAccess("denied by the test".into())
    }

    pub(crate) struct Entry(Key);
    impl Entry {
        pub(crate) fn new(service: &str, account: &str) -> Result<Self> {
            Ok(Self((service.into(), account.into())))
        }
        pub(crate) fn get_secret(&self) -> Result<Vec<u8>> {
            store().secrets.get(&self.0).cloned().ok_or(Error::NoEntry)
        }
        pub(crate) fn set_secret(&self, secret: &[u8]) -> Result<()> {
            store().secrets.insert(self.0.clone(), secret.to_vec());
            Ok(())
        }
        pub(crate) fn delete_credential(&self) -> Result<()> {
            let mut store = store();
            if store.undeletable.contains(&self.0) {
                return Err(denied());
            }
            store
                .secrets
                .remove(&self.0)
                .map(|_| ())
                .ok_or(Error::NoEntry)
        }
        pub(crate) fn deny_deletion(&self, deny: bool) {
            if deny {
                store().undeletable.insert(self.0.clone());
            } else {
                store().undeletable.remove(&self.0);
            }
        }
    }
}

#[cfg(target_os = "android")]
pub(super) use android::Entry;
#[cfg(target_os = "android")]
pub(super) use android_keyring_core::Error;

#[cfg(target_os = "android")]
mod android {
    use android_keyring_core::{api::CredentialStoreApi, Result};
    use android_native_keyring_store::Store;
    use std::collections::HashMap;

    pub(crate) struct Entry(android_keyring_core::Entry);

    impl Entry {
        pub(crate) fn new(service: &str, account: &str) -> Result<Self> {
            // Tauri Mobile initializes ndk-context before its App setup.
            // Separate production/test services select separate wrapping keys
            // and encrypted preferences; device/onboarding/recovery accounts
            // retain the same names and payload formats as other platforms.
            let store = Store::new_with_configuration(&HashMap::from([
                ("name", service),
                ("filename", service),
            ]))?;
            Ok(Self(store.build(service, account, None)?))
        }

        pub(crate) fn get_secret(&self) -> Result<Vec<u8>> {
            self.0.get_secret()
        }

        pub(crate) fn set_secret(&self, secret: &[u8]) -> Result<()> {
            self.0.set_secret(secret)
        }

        pub(crate) fn delete_credential(&self) -> Result<()> {
            self.0.delete_credential()
        }
    }
}
