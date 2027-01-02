//! Replaces organization keys without a recovery (#63). One call creates the
//! new keys and seals them for every device that stays and for the recovery
//! backup, so nobody entitled to them is left behind. Nothing is stored here:
//! the App publishes all envelopes, the version change and any revocation in
//! one transaction, and a transaction that fails leaves every old key valid.
use super::keyrings::{self, OrganizationSource, Rotation, Scoped};
use super::*;
use serde::Deserialize;

const MAX_DEVICES: usize = 64;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
struct Recipient {
    address: String,
    encryption_public_key: String,
    /// The one organization this device may read; absent for a root device.
    organization_id: Option<String>,
}
#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
struct Recovery {
    address: String,
    signing_public_key: String,
    encryption_public_key: String,
}
#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
struct Request {
    network: String,
    encrypted_keys: String,
    organizations: Vec<OrganizationSource>,
    recovery: Recovery,
    devices: Vec<Recipient>,
}
#[derive(Serialize, Debug, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DeviceEnvelope {
    pub address: String,
    pub encrypted_keys: String,
}
#[derive(Serialize, Debug)]
#[serde(rename_all = "camelCase")]
pub struct OrganizationRotation {
    pub rotations: Vec<Rotation>,
    pub encrypted_device_keys: String,
    pub encrypted_backup: String,
    pub devices: Vec<DeviceEnvelope>,
}
impl DeviceVault {
    pub fn rotate_organization_keys(
        &self,
        profile: &str,
        request: &str,
    ) -> Result<OrganizationRotation> {
        if request.len() > 200_000 {
            return Err(VaultError::InvalidEnvelope);
        }
        let request: Request =
            serde_json::from_str(request).map_err(|_| VaultError::InvalidEnvelope)?;
        let keys = self.load_for(profile, Operation::Sign)?;
        rotate(&keys, profile, &request)
    }
}
#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
struct HeldRequest {
    network: String,
    encrypted_keys: String,
}
impl DeviceVault {
    /// Which organizations this device holds keys for; `None` means all of the
    /// identity's organizations. Names only, never a key.
    pub fn organizations_with_keys(
        &self,
        profile: &str,
        request: &str,
    ) -> Result<Option<Vec<String>>> {
        if request.len() > 100_000 {
            return Err(VaultError::InvalidEnvelope);
        }
        let request: HeldRequest =
            serde_json::from_str(request).map_err(|_| VaultError::InvalidEnvelope)?;
        onboarding::network_index(&request.network).map_err(|_| VaultError::InvalidEnvelope)?;
        let keys = self.load_for(profile, Operation::Decrypt)?;
        let secret = StaticSecret::from(
            <[u8; 32]>::try_from(&keys[36..68]).map_err(|_| VaultError::InvalidStoredKey)?,
        );
        keyrings::held(&records::unwrap(
            &records::encoded(&request.encrypted_keys, 65_536)?,
            &secret,
            &format!(
                "fractalmind.device-keys.v1:{}:{}",
                request.network,
                public(profile, &keys)?.address
            ),
        )?)
    }
}
fn encoded(ring: &Scoped) -> Result<Zeroizing<Vec<u8>>> {
    serde_json::to_vec(ring)
        .map(Zeroizing::new)
        .map_err(|_| VaultError::InvalidEnvelope)
}
fn rotate(keys: &[u8], profile: &str, request: &Request) -> Result<OrganizationRotation> {
    onboarding::network_index(&request.network).map_err(|_| VaultError::InvalidEnvelope)?;
    if request.devices.len() > MAX_DEVICES {
        return Err(VaultError::InvalidEnvelope);
    }
    let device = public(profile, keys)?;
    let context =
        |address: &str| format!("fractalmind.device-keys.v1:{}:{address}", request.network);
    let secret = StaticSecret::from(
        <[u8; 32]>::try_from(&keys[36..68]).map_err(|_| VaultError::InvalidStoredKey)?,
    );
    let current = records::unwrap(
        &records::encoded(&request.encrypted_keys, 65_536)?,
        &secret,
        &context(&device.address),
    )?;
    let (ring, rotations) = keyrings::rotate(&current, &request.organizations)?;
    if rotations.is_empty() {
        return Err(VaultError::InvalidEnvelope);
    }
    let ring = encoded(&ring)?;
    let seal = |plain: &[u8], key: &str, context: &str| -> Result<String> {
        Ok(STANDARD.encode(onboarding::wrap(
            plain,
            &onboarding::decode_public(key)?,
            context,
        )?))
    };
    // The backup is the way back when every device is gone: bind it to the
    // recovery key the chain names, not just to an address in the request.
    let mut hash = Blake2b::<U32>::new();
    hash.update([0u8]);
    hash.update(onboarding::decode_public(
        &request.recovery.signing_public_key,
    )?);
    if request.recovery.address != format!("0x{}", hex::encode(hash.finalize())) {
        return Err(VaultError::InvalidEnvelope);
    }
    let encrypted_device_keys = seal(
        &ring,
        &device.encryption_public_key,
        &context(&device.address),
    )?;
    // Never replace this device's working keys with something it cannot open.
    let reopened = records::unwrap(
        &records::encoded(&encrypted_device_keys, 65_536)?,
        &secret,
        &context(&device.address),
    )?;
    if *reopened != *ring {
        return Err(VaultError::InvalidEnvelope);
    }
    let mut seen = std::collections::BTreeSet::from([device.address.as_str()]);
    let mut devices = Vec::with_capacity(request.devices.len());
    for recipient in &request.devices {
        keyrings::id(&recipient.address)?;
        if !seen.insert(recipient.address.as_str()) {
            return Err(VaultError::InvalidEnvelope);
        }
        let scoped = match &recipient.organization_id {
            None => None,
            Some(organization) => {
                let rotation = rotations
                    .iter()
                    .find(|rotation| &rotation.organization_id == organization)
                    .ok_or(VaultError::InvalidEnvelope)?;
                Some(encoded(&keyrings::for_organization(
                    &ring,
                    organization,
                    &rotation.new_version,
                    request.organizations.len(),
                )?)?)
            }
        };
        devices.push(DeviceEnvelope {
            address: recipient.address.clone(),
            encrypted_keys: seal(
                scoped.as_ref().unwrap_or(&ring),
                &recipient.encryption_public_key,
                &context(&recipient.address),
            )?,
        });
    }
    Ok(OrganizationRotation {
        encrypted_backup: seal(
            &ring,
            &request.recovery.encryption_public_key,
            &format!(
                "fractalmind.recovery-backup.v1:{}:{}",
                request.network, request.recovery.address
            ),
        )?,
        encrypted_device_keys,
        rotations,
        devices,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    const ORG: &str = "0x1111111111111111111111111111111111111111111111111111111111111111";
    const OTHER: &str = "0x2222222222222222222222222222222222222222222222222222222222222222";

    fn keys(seed: u8) -> Vec<u8> {
        let mut keys = MAGIC.to_vec();
        keys.extend_from_slice(&[seed; 64]);
        keys
    }
    fn secret(seed: u8) -> StaticSecret {
        StaticSecret::from([seed; 32])
    }
    fn open(envelope: &str, seed: u8, context: &str) -> Result<Zeroizing<Vec<u8>>> {
        records::unwrap(
            &STANDARD.decode(envelope).unwrap(),
            &secret(seed),
            &format!("{context}:{}", public("p", &keys(seed)).unwrap().address),
        )
    }
    const DEVICE: &str = "fractalmind.device-keys.v1:localnet";
    const BACKUP: &str = "fractalmind.recovery-backup.v1:localnet";
    /// A root device holding two organizations with separate keys.
    fn request() -> Request {
        let own = public("p", &keys(1)).unwrap();
        let ring = format!(
            r#"{{"format":2,"organizations":{{"{ORG}":{{"currentVersion":"1","contentKey":"{0}","historicalKeys":{{"1":"{0}"}}}},"{OTHER}":{{"currentVersion":"1","contentKey":"{1}","historicalKeys":{{"1":"{1}"}}}}}}}}"#,
            "aa".repeat(32),
            "bb".repeat(32)
        );
        let recovery = public("p", &keys(9)).unwrap();
        let source = |id: &str, rotate| OrganizationSource {
            organization_id: id.into(),
            key_version: "1".into(),
            rotate,
        };
        let recipient = |seed, organization: Option<&str>| {
            let device = public("p", &keys(seed)).unwrap();
            Recipient {
                address: device.address,
                encryption_public_key: device.encryption_public_key,
                organization_id: organization.map(Into::into),
            }
        };
        Request {
            network: "localnet".into(),
            encrypted_keys: STANDARD.encode(
                onboarding::wrap(
                    ring.as_bytes(),
                    PublicKey::from(&secret(1)).as_bytes(),
                    &format!("{DEVICE}:{}", own.address),
                )
                .unwrap(),
            ),
            organizations: vec![source(ORG, true), source(OTHER, false)],
            recovery: Recovery {
                address: recovery.address,
                signing_public_key: recovery.signing_public_key,
                encryption_public_key: recovery.encryption_public_key,
            },
            devices: vec![recipient(2, None), recipient(3, Some(ORG))],
        }
    }
    #[test]
    fn every_remaining_device_and_the_backup_get_the_same_new_key() {
        let out = rotate(&keys(1), "p", &request()).unwrap();
        assert_eq!(out.rotations.len(), 1);
        assert_eq!(out.rotations[0].new_version, "2");
        let own = open(&out.encrypted_device_keys, 1, DEVICE).unwrap();
        let key = keyrings::select(&own, ORG, "2").unwrap();
        assert_ne!(*key, [0xaa; 32]);
        let rings = [
            open(&out.devices[0].encrypted_keys, 2, DEVICE).unwrap(),
            open(&out.devices[1].encrypted_keys, 3, DEVICE).unwrap(),
            open(&out.encrypted_backup, 9, BACKUP).unwrap(),
        ];
        for ring in &rings {
            assert_eq!(*keyrings::select(ring, ORG, "2").unwrap(), *key);
            // Earlier content stays readable.
            assert_eq!(*keyrings::select(ring, ORG, "1").unwrap(), [0xaa; 32]);
        }
        // The scoped device learns nothing about the other organization, and
        // that one keeps its key everywhere else.
        assert!(keyrings::select(&rings[1], OTHER, "1").is_err());
        assert_eq!(*keyrings::select(&own, OTHER, "1").unwrap(), [0xbb; 32]);
        assert!(keyrings::select(&own, OTHER, "2").is_err());
        // No envelope opens for a device it was not sealed for.
        assert!(open(&out.devices[0].encrypted_keys, 3, DEVICE).is_err());
    }
    #[test]
    fn reports_which_organizations_have_keys() {
        let vault = DeviceVault::new("org.fractalmind.app.device.test", PathBuf::new());
        vault.start_session("test-held", Zeroizing::new(keys(1)));
        let held = |encrypted_keys: String| {
            vault.organizations_with_keys(
                "test-held",
                &serde_json::json!({ "network": "localnet", "encryptedKeys": encrypted_keys })
                    .to_string(),
            )
        };
        assert_eq!(
            held(request().encrypted_keys),
            Ok(Some(vec![ORG.to_string(), OTHER.to_string()]))
        );
        assert_eq!(held("".into()), Err(VaultError::InvalidEnvelope));
    }
    #[test]
    fn incomplete_or_misdirected_requests_are_refused() {
        let refused = |change: &dyn Fn(&mut Request)| {
            let mut value = request();
            change(&mut value);
            rotate(&keys(1), "p", &value).unwrap_err()
        };
        // Nothing to rotate, or a stale version.
        refused(&|r| r.organizations[0].rotate = false);
        refused(&|r| r.organizations[0].key_version = "2".into());
        // This device or any device twice; a scope that is not rotating.
        refused(&|r| r.devices[0].address = public("p", &keys(1)).unwrap().address);
        refused(&|r| r.devices[1].address = r.devices[0].address.clone());
        refused(&|r| r.devices[1].organization_id = Some(OTHER.into()));
        // A backup for someone else's recovery key, or an unusable key.
        refused(&|r| r.recovery.address = r.devices[0].address.clone());
        refused(&|r| r.devices[0].encryption_public_key = STANDARD.encode([0u8; 32]));
        refused(&|r| r.network = "elsewhere".into());
        // Another device's envelope.
        assert!(rotate(&keys(2), "p", &request()).is_err());
    }
}
