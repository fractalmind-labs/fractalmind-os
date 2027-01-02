//! Removes the recovery entropy from the OS store once it has done its work.
//!
//! Setup and recovery need it until their transaction is on chain. Afterwards
//! it only adds risk: whoever reads the store could take over the identity.
//! It may also be the last copy. A root device grant expires and can only be
//! renewed with the recovery code, so deleting a code that was never saved
//! locks the person out for good. Deletion therefore needs two things: the
//! caller's claim that the chain names this recovery key, and a record that
//! the person entered this very code back. The vault itself never reads the
//! chain, and a wrong claim alone cannot remove an unconfirmed code.
use super::*;

/// The public half of a confirmed recovery code. It is written when the person
/// enters the code back and stays after the secret is gone, so an interrupted
/// setup can still find its Human.
const CONFIRMED: &[u8; 4] = b"FMC1";

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum RecoverySecretKind {
    /// Nothing to remove.
    None,
    /// The code created with this identity.
    Onboarding,
    /// A recovery that already holds its replacement code.
    Recovery,
    /// A recovery still working with the person's original code.
    Imported,
}
/// What the OS store still holds for a profile. Public material only.
#[derive(Serialize, Debug, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct RecoverySecretStatus {
    pub kind: RecoverySecretKind,
    pub confirmed: bool,
    /// The recovery key the chain must name before the secret may go.
    pub recovery: Option<DevicePublic>,
}
#[derive(Serialize, Debug, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct RecoveryConfirmed {
    pub format: u8,
    pub network: String,
    pub device: DevicePublic,
    pub recovery: DevicePublic,
}
/// A stored secret and the one entropy whose code the person must keep.
struct Held {
    kind: RecoverySecretKind,
    entropy: Zeroizing<Vec<u8>>,
}

fn record(network: &str, recovery: &DevicePublic) -> Result<Vec<u8>> {
    let mut bytes = CONFIRMED.to_vec();
    bytes.push(onboarding::network_index(network)?);
    bytes.extend_from_slice(&onboarding::decode_public(&recovery.signing_public_key)?);
    bytes.extend_from_slice(&onboarding::decode_public(&recovery.encryption_public_key)?);
    Ok(bytes)
}

impl DeviceVault {
    pub(super) fn confirmed_entry(&self, profile: &str) -> Result<keyring::Entry> {
        validate_profile(profile)?;
        if self.service == "org.fractalmind.app.device.test" && !profile.starts_with("test-") {
            return Err(VaultError::InvalidProfile);
        }
        keyring::Entry::new(&self.service, &format!("recovery-confirmed-v1-{profile}"))
            .map_err(|_| VaultError::StorageUnavailable)
    }
    fn held(&self, profile: &str, network: &str) -> Result<Option<Held>> {
        match self.load_recovery(profile, network) {
            Ok(stored) => {
                let (kind, range) = if stored.starts_with(recovery::PREPARED) {
                    (RecoverySecretKind::Recovery, 37..69)
                } else {
                    (RecoverySecretKind::Imported, 5..37)
                };
                return Ok(Some(Held {
                    kind,
                    entropy: Zeroizing::new(stored[range].to_vec()),
                }));
            }
            Err(VaultError::NotInitialized) => (),
            Err(error) => return Err(error),
        }
        match self.load_onboarding(profile, network) {
            Ok(stored) => Ok(Some(Held {
                kind: RecoverySecretKind::Onboarding,
                entropy: Zeroizing::new(stored[5..37].to_vec()),
            })),
            Err(VaultError::NotInitialized) => Ok(None),
            Err(error) => Err(error),
        }
    }
    fn confirmed_record(&self, profile: &str) -> Result<Option<Vec<u8>>> {
        match self.confirmed_entry(profile)?.get_secret() {
            Ok(bytes) if bytes.len() == 69 && bytes.starts_with(CONFIRMED) => Ok(Some(bytes)),
            Ok(_) => Err(VaultError::InvalidStoredKey),
            Err(keyring::Error::NoEntry) => Ok(None),
            Err(_) => Err(VaultError::StorageUnavailable),
        }
    }
    /// Reports whether recovery entropy is still stored, and whether it may go
    /// as soon as the chain names its key. Reads nothing else once it is gone.
    pub fn recovery_secret_status(
        &self,
        profile: &str,
        network: &str,
    ) -> Result<RecoverySecretStatus> {
        self.load(profile)?;
        let Some(held) = self.held(profile, network)? else {
            return Ok(RecoverySecretStatus {
                kind: RecoverySecretKind::None,
                confirmed: false,
                recovery: None,
            });
        };
        let recovery = public(profile, &onboarding::derived_keys(&held.entropy)?)?;
        let confirmed = held.kind != RecoverySecretKind::Imported
            && self.confirmed_record(profile)?.as_deref()
                == Some(record(network, &recovery)?.as_slice());
        Ok(RecoverySecretStatus {
            kind: held.kind,
            confirmed,
            recovery: Some(recovery),
        })
    }
    /// Shows the code again while it is still stored, so a person who has not
    /// saved it is never asked to confirm something they cannot see. Needs the
    /// unlocked session; impossible once the secret has been removed.
    pub fn reveal_recovery_code(&self, profile: &str, network: &str) -> Result<String> {
        self.load(profile)?;
        match self.held(profile, network)? {
            // The original code of an unfinished recovery came from the person.
            Some(held) if held.kind != RecoverySecretKind::Imported => {
                Ok(recovery::code(&held.entropy, network))
            }
            _ => Err(VaultError::NotInitialized),
        }
    }
    /// Records that the person holds the code: what they entered must be the
    /// stored one, exactly. Changes nothing else and may be repeated.
    pub fn confirm_recovery_code(&self, profile: &str, network: &str, code: &str) -> Result<()> {
        self.load(profile)?;
        let entered = recovery::parse_code(code, network)?;
        let _lock = self.recovery_lock(profile)?;
        let held = match self.held(profile, network)? {
            Some(held) if held.kind != RecoverySecretKind::Imported => held,
            _ => return Err(VaultError::NotInitialized),
        };
        if entered.as_slice() != held.entropy.as_slice() {
            return Err(VaultError::InvalidRecovery);
        }
        let record = record(
            network,
            &public(profile, &onboarding::derived_keys(&held.entropy)?)?,
        )?;
        self.confirmed_entry(profile)?
            .set_secret(&record)
            .map_err(|_| VaultError::StorageUnavailable)?;
        if self.confirmed_record(profile)?.as_deref() != Some(record.as_slice()) {
            return Err(VaultError::StorageUnavailable);
        }
        Ok(())
    }
    /// Deletes the recovery entropy after setup or recovery is on chain.
    /// `recovery_address` is the address the caller read from the chain for
    /// this Human. Repeating it after success is harmless; on failure the
    /// secret and the confirmation both remain, so it can be retried.
    pub fn complete_recovery_secret(
        &self,
        profile: &str,
        network: &str,
        recovery_address: &str,
    ) -> Result<()> {
        self.load(profile)?;
        let _lock = self.recovery_lock(profile)?;
        let Some(held) = self.held(profile, network)? else {
            return match self.confirmed_public(profile, network) {
                Ok(done) if done.recovery.address == recovery_address => Ok(()),
                Ok(_) => Err(VaultError::InvalidRecovery),
                Err(error) => Err(error),
            };
        };
        let recovery = public(profile, &onboarding::derived_keys(&held.entropy)?)?;
        if held.kind == RecoverySecretKind::Imported || recovery.address != recovery_address {
            return Err(VaultError::InvalidRecovery);
        }
        if self.confirmed_record(profile)?.as_deref()
            != Some(record(network, &recovery)?.as_slice())
        {
            return Err(VaultError::RecoveryNotConfirmed);
        }
        let entry = match held.kind {
            RecoverySecretKind::Onboarding => self.onboarding_entry(profile)?,
            _ => self.recovery_entry(profile)?,
        };
        match entry.delete_credential() {
            Ok(()) | Err(keyring::Error::NoEntry) => (),
            Err(_) => return Err(VaultError::StorageUnavailable),
        }
        // Report success only when the store itself says the secret is gone.
        match entry.get_secret() {
            Err(keyring::Error::NoEntry) => Ok(()),
            Ok(bytes) => {
                let _secret = Zeroizing::new(bytes);
                Err(VaultError::StorageUnavailable)
            }
            Err(_) => Err(VaultError::StorageUnavailable),
        }
    }
    /// The public recovery record of a confirmed code. Setup resumes from this
    /// after the identity is on chain and its entropy is gone.
    pub fn confirmed_public(&self, profile: &str, network: &str) -> Result<RecoveryConfirmed> {
        let device = self.public(profile)?;
        let bytes = self
            .confirmed_record(profile)?
            .ok_or(VaultError::NotInitialized)?;
        if bytes[4] != onboarding::network_index(network)? {
            return Err(VaultError::InvalidRecovery);
        }
        let mut hash = Blake2b::<U32>::new();
        hash.update([0]);
        hash.update(&bytes[5..37]);
        Ok(RecoveryConfirmed {
            format: 1,
            network: network.into(),
            device,
            recovery: DevicePublic {
                format: 1,
                profile: profile.into(),
                address: format!("0x{}", hex::encode(hash.finalize())),
                signing_public_key: STANDARD.encode(&bytes[5..37]),
                encryption_public_key: STANDARD.encode(&bytes[37..69]),
            },
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A vault of its own per test: entries are shared by the whole process.
    fn vault(name: &str) -> (DeviceVault, String) {
        let locks = std::env::temp_dir().join(format!("fm-vault-{}-{name}", std::process::id()));
        (
            DeviceVault::new("org.fractalmind.app.device.test", locks),
            format!("test-{name}"),
        )
    }
    fn stores_secret(entry: Result<keyring::Entry>) -> bool {
        entry.unwrap().get_secret().is_ok()
    }
    /// A recovery waiting for its transaction, as prepare_recovery leaves it.
    fn prepare(vault: &DeviceVault, profile: &str, next: [u8; 32]) -> DevicePublic {
        vault
            .import_recovery(profile, "localnet", &recovery::code(&[7; 32], "localnet"))
            .unwrap();
        let mut stored = recovery::PREPARED.to_vec();
        stored.push(0);
        stored.extend_from_slice(&[7; 32]);
        stored.extend_from_slice(&next);
        stored.extend_from_slice(&[0; 32]);
        stored.extend_from_slice(br#"{"keyring":{"format":2,"organizations":{}},"rotations":[]}"#);
        vault
            .recovery_entry(profile)
            .unwrap()
            .set_secret(&stored)
            .unwrap();
        public(profile, &onboarding::derived_keys(&next).unwrap()).unwrap()
    }

    #[test]
    fn a_code_the_person_never_entered_back_is_never_deleted() {
        let (vault, profile) = vault("unconfirmed");
        let created = vault.create_onboarding(&profile, "localnet").unwrap();
        let address = &created.public.recovery.address;
        assert_eq!(
            vault.complete_recovery_secret(&profile, "localnet", address),
            Err(VaultError::RecoveryNotConfirmed)
        );
        assert!(stores_secret(vault.onboarding_entry(&profile)));
        // It can still be shown, so the person can save it and try again.
        assert_eq!(
            vault.reveal_recovery_code(&profile, "localnet").unwrap(),
            created.recovery_code
        );
        // A valid code for another identity is not this one.
        assert_eq!(
            vault.confirm_recovery_code(
                &profile,
                "localnet",
                &recovery::code(&[9; 32], "localnet")
            ),
            Err(VaultError::InvalidRecovery)
        );
        assert!(
            !vault
                .recovery_secret_status(&profile, "localnet")
                .unwrap()
                .confirmed
        );
    }

    #[test]
    fn setup_deletes_the_secret_once_and_still_finds_its_human() {
        let (vault, profile) = vault("onboarding");
        let created = vault.create_onboarding(&profile, "localnet").unwrap();
        let address = &created.public.recovery.address;
        vault
            .confirm_recovery_code(&profile, "localnet", &created.recovery_code)
            .unwrap();
        // Confirming alone removes nothing: the identity transaction needs it.
        let status = vault.recovery_secret_status(&profile, "localnet").unwrap();
        assert_eq!(status.kind, RecoverySecretKind::Onboarding);
        assert!(status.confirmed);
        assert_eq!(status.recovery.as_ref(), Some(&created.public.recovery));
        // The chain must name this recovery key.
        assert_eq!(
            vault.complete_recovery_secret(&profile, "localnet", "0x00"),
            Err(VaultError::InvalidRecovery)
        );
        assert!(stores_secret(vault.onboarding_entry(&profile)));
        for _ in 0..2 {
            vault
                .complete_recovery_secret(&profile, "localnet", address)
                .unwrap();
            assert!(!stores_secret(vault.onboarding_entry(&profile)));
        }
        assert_eq!(
            vault
                .recovery_secret_status(&profile, "localnet")
                .unwrap()
                .kind,
            RecoverySecretKind::None
        );
        assert_eq!(
            vault.reveal_recovery_code(&profile, "localnet"),
            Err(VaultError::NotInitialized)
        );
        // What remains is public and enough to resume the setup.
        let done = vault.confirmed_public(&profile, "localnet").unwrap();
        assert_eq!(done.recovery, created.public.recovery);
        assert_eq!(done.device, created.public.device);
        assert!(vault.confirmed_public(&profile, "devnet").is_err());
        // The device keeps its own keys and cannot start a second identity.
        assert!(vault.unlock(&profile).is_ok());
        assert_eq!(
            vault.create_onboarding(&profile, "localnet").err(),
            Some(VaultError::AlreadyInitialized)
        );
    }

    #[test]
    fn a_failed_deletion_keeps_everything_and_can_be_retried() {
        let (vault, profile) = vault("denied");
        let created = vault.create_onboarding(&profile, "localnet").unwrap();
        let address = &created.public.recovery.address;
        vault
            .confirm_recovery_code(&profile, "localnet", &created.recovery_code)
            .unwrap();
        let entry = vault.onboarding_entry(&profile).unwrap();
        entry.deny_deletion(true);
        assert_eq!(
            vault.complete_recovery_secret(&profile, "localnet", address),
            Err(VaultError::StorageUnavailable)
        );
        let status = vault.recovery_secret_status(&profile, "localnet").unwrap();
        assert!(status.confirmed && status.kind == RecoverySecretKind::Onboarding);
        entry.deny_deletion(false);
        vault
            .complete_recovery_secret(&profile, "localnet", address)
            .unwrap();
        assert!(!stores_secret(vault.onboarding_entry(&profile)));
    }

    #[test]
    fn recovery_keeps_both_codes_until_the_replacement_is_confirmed_and_on_chain() {
        let (vault, profile) = vault("recovery");
        let next = prepare(&vault, &profile, [8; 32]);
        let (old_code, next_code) = (
            recovery::code(&[7; 32], "localnet"),
            recovery::code(&[8; 32], "localnet"),
        );
        // The original code does not confirm the replacement.
        assert_eq!(
            vault.confirm_recovery_code(&profile, "localnet", &old_code),
            Err(VaultError::InvalidRecovery)
        );
        assert_eq!(
            vault.reveal_recovery_code(&profile, "localnet").unwrap(),
            next_code
        );
        vault
            .confirm_recovery_code(&profile, "localnet", &next_code)
            .unwrap();
        // While the chain still names the original key, recovery is unfinished.
        let old = public(&profile, &onboarding::derived_keys(&[7; 32]).unwrap()).unwrap();
        assert_eq!(
            vault.complete_recovery_secret(&profile, "localnet", &old.address),
            Err(VaultError::InvalidRecovery)
        );
        assert!(stores_secret(vault.recovery_entry(&profile)));
        vault
            .complete_recovery_secret(&profile, "localnet", &next.address)
            .unwrap();
        assert!(!stores_secret(vault.recovery_entry(&profile)));
        assert!(vault.unlock(&profile).is_ok());
    }

    #[test]
    fn an_imported_code_is_neither_shown_nor_deleted() {
        let (vault, profile) = vault("imported");
        let code = recovery::code(&[6; 32], "localnet");
        let imported = vault.import_recovery(&profile, "localnet", &code).unwrap();
        assert_eq!(
            vault
                .recovery_secret_status(&profile, "localnet")
                .unwrap()
                .kind,
            RecoverySecretKind::Imported
        );
        assert_eq!(
            vault.reveal_recovery_code(&profile, "localnet"),
            Err(VaultError::NotInitialized)
        );
        assert_eq!(
            vault.confirm_recovery_code(&profile, "localnet", &code),
            Err(VaultError::NotInitialized)
        );
        assert_eq!(
            vault.complete_recovery_secret(&profile, "localnet", &imported.recovery.address),
            Err(VaultError::InvalidRecovery)
        );
        assert!(stores_secret(vault.recovery_entry(&profile)));
    }

    #[test]
    fn every_step_needs_the_unlocked_session() {
        let (vault, profile) = vault("locked");
        let created = vault.create_onboarding(&profile, "localnet").unwrap();
        vault.lock(None).unwrap();
        let address = &created.public.recovery.address;
        let code = &created.recovery_code;
        assert_eq!(
            vault.recovery_secret_status(&profile, "localnet"),
            Err(VaultError::Locked)
        );
        assert_eq!(
            vault.confirm_recovery_code(&profile, "localnet", code),
            Err(VaultError::Locked)
        );
        assert_eq!(
            vault.complete_recovery_secret(&profile, "localnet", address),
            Err(VaultError::Locked)
        );
        assert_eq!(
            vault.confirmed_public(&profile, "localnet"),
            Err(VaultError::Locked)
        );
        assert!(stores_secret(vault.onboarding_entry(&profile)));
    }
}
