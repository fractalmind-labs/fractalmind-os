/// Chat channels: which Host runs a channel, and which chat accounts speak for
/// whom.
///
/// A chat account is not a device. What it may do is limited to reading,
/// asking, adding information, pausing and talking; the list below has no entry
/// for approving, executing or managing, and no function here turns a chat
/// account into a device. Agreeing in a chat changes nothing on the chain.
///
/// A bot token may only be used in one place, or messages are answered twice.
/// So a channel has one binding for good, and moving it to another Host changes
/// that binding: the old Host stops being named the moment the new one is.
///
/// The token itself never comes here, not even encrypted. The binding holds the
/// hash of the envelope a device sent to the Host, so a Host only takes
/// credentials that a managing device approved.
module fractalmind_collab::channel {
    use std::bcs;
    use std::hash;
    use std::string::{Self, String};
    use sui::clock::{Self, Clock};
    use sui::ed25519;
    use sui::event;
    use sui::table::{Self, Table};
    use fractalmind_protocol::organization::Organization;
    use fractalmind_protocol::identity::{Self, HumanIdentity, DeviceGrant};
    use fractalmind_protocol::host::{Self, HostMembership, CoordinatorBinding};

    const E_INPUT: u64 = 9841;
    const E_SCOPE: u64 = 9842;
    const E_VERSION: u64 = 9843;
    const E_EXPIRED: u64 = 9844;
    const E_CONFLICT: u64 = 9845;
    const E_REVOKED: u64 = 9846;
    const E_PROOF: u64 = 9847;

    const MAX_CHANNELS: u64 = 32;
    const MAX_ACCOUNTS: u64 = 256;
    /// How long a code typed in a chat can lead to a link.
    const MAX_CODE_TTL_MS: u64 = 600000;

    public struct Directory has key { id: UID, organizations: Table<ID, Channels> }
    public struct Channels has store {
        all: vector<ID>,
        /// One channel, one binding, whatever its state.
        accounts: Table<vector<u8>, ID>,
    }

    /// Organization, channel, Host, version and state in one place.
    public struct ChannelBinding has key {
        id: UID, org_id: ID,
        kind: String,
        /// Hash of the public id of the bot or app, so that the same one cannot
        /// be bound twice.
        channel_hash: vector<u8>,
        membership_id: ID, membership_version: u64, host_address: address,
        enabled: bool, version: u64,
        /// Hash of the sealed credentials the Host may use.
        credential_hash: vector<u8>,
        approved_human: ID, approved_device: address, approved_grant: ID, updated_at_ms: u64,
        /// Live links by account tag, and the same as a list for reading.
        accounts: Table<vector<u8>, ID>,
        links: vector<ID>,
        used_codes: Table<vector<u8>, bool>,
    }

    /// One chat account that speaks for one person in one organization.
    public struct ChannelGrant has key {
        id: UID, org_id: ID, binding_id: ID,
        /// Keyed hash of the account. The key is private to the organization's
        /// devices and the Host: chat ids and phone numbers are short enough to
        /// be guessed from a plain hash.
        account_tag: vector<u8>,
        human_id: ID, human_generation: u64,
        actions: vector<String>,
        version: u64, revoked: bool,
        approved_device: address, approved_grant: ID, created_at_ms: u64,
    }

    /// What the channel's Host signs after the code arrived in the chat.
    public struct LinkProof has copy, drop, store {
        domain: vector<u8>, org_id: ID, binding_id: ID, binding_version: u64,
        membership_id: ID, membership_version: u64,
        code_hash: vector<u8>, account_tag: vector<u8>, expires_at_ms: u64,
    }
    /// Ties a code to the person it was made for.
    public struct LinkCode has copy, drop, store { domain: vector<u8>, binding_id: ID, human_id: ID, code: vector<u8> }

    public struct BindingChanged has copy, drop {
        binding_id: ID, org_id: ID, kind: String, membership_id: ID, host_address: address,
        enabled: bool, version: u64, by_human: ID, at_ms: u64,
    }
    public struct GrantChanged has copy, drop {
        grant_id: ID, binding_id: ID, org_id: ID, human_id: ID, version: u64, revoked: bool, at_ms: u64,
    }

    fun init(ctx: &mut TxContext) {
        transfer::share_object(Directory { id: object::new(ctx), organizations: table::new(ctx) });
    }

    fun known_kind(kind: &String): bool {
        let k = string::as_bytes(kind);
        *k == b"telegram" || *k == b"feishu" || *k == b"slack" || *k == b"discord" || *k == b"imessage"
    }
    /// The whole list. Approving, executing and managing are not in it.
    fun chat_action(action: &String): bool {
        let a = string::as_bytes(action);
        *a == b"read" || *a == b"ask" || *a == b"supplement" || *a == b"pause" || *a == b"converse"
    }

    // ===== Which Host runs a channel =====

    public fun bind(
        directory: &mut Directory, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        member: &HostMembership, coordinator: &CoordinatorBinding,
        kind: String, channel_hash: vector<u8>, credential_hash: vector<u8>, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        identity::assert_can(human, grant, org, identity::manage_hosts_action(), clock, ctx);
        host::assert_member(org, member, coordinator, clock);
        assert!(known_kind(&kind) && channel_hash.length() == 32 && credential_hash.length() == 32, E_INPUT);
        let org_id = object::id(org);
        if (!directory.organizations.contains(org_id))
            directory.organizations.add(org_id, Channels { all: vector[], accounts: table::new(ctx) });
        let channels = directory.organizations.borrow_mut(org_id);
        // Move the existing binding instead of making a second one.
        assert!(!channels.accounts.contains(channel_hash) && channels.all.length() < MAX_CHANNELS, E_CONFLICT);
        let binding = ChannelBinding {
            id: object::new(ctx), org_id, kind, channel_hash,
            membership_id: object::id(member), membership_version: host::membership_version(member), host_address: host::membership_host_address(member),
            enabled: true, version: 1, credential_hash,
            approved_human: object::id(human), approved_device: ctx.sender(), approved_grant: object::id(grant), updated_at_ms: clock::timestamp_ms(clock),
            accounts: table::new(ctx), links: vector[], used_codes: table::new(ctx),
        };
        let id = object::id(&binding);
        channels.accounts.add(channel_hash, id);
        channels.all.push_back(id);
        binding_changed(&binding);
        transfer::share_object(binding);
        id
    }
    /// Another Host, or new credentials for the same one. The Host that was
    /// named before needs no say: it may be lost.
    public fun rebind(
        binding: &mut ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        member: &HostMembership, coordinator: &CoordinatorBinding,
        expected_version: u64, credential_hash: vector<u8>, clock: &Clock, ctx: &TxContext,
    ) {
        managing(binding, org, human, grant, expected_version, clock, ctx);
        host::assert_member(org, member, coordinator, clock);
        // The same envelope would mean the old Host's copy still opens.
        assert!(credential_hash.length() == 32 && credential_hash != binding.credential_hash, E_INPUT);
        binding.membership_id = object::id(member);
        binding.membership_version = host::membership_version(member);
        binding.host_address = host::membership_host_address(member);
        binding.credential_hash = credential_hash;
        updated(binding, human, grant, clock, ctx);
    }
    public fun set_enabled(
        binding: &mut ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        expected_version: u64, enabled: bool, clock: &Clock, ctx: &TxContext,
    ) {
        managing(binding, org, human, grant, expected_version, clock, ctx);
        assert!(binding.enabled != enabled, E_CONFLICT);
        binding.enabled = enabled;
        updated(binding, human, grant, clock, ctx);
    }

    // ===== Which chat account speaks for whom =====

    /// The person typed `code` in the chat, the Host signed which account it
    /// came from, and now a managing device of the same person confirms.
    public fun link(
        binding: &mut ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        member: &HostMembership, coordinator: &CoordinatorBinding,
        code: vector<u8>, account_tag: vector<u8>, expires_at_ms: u64, host_signature: vector<u8>,
        actions: vector<String>, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        serving(binding, org, member, coordinator, clock);
        assert!(code.length() == 16, E_INPUT);
        let code_hash = link_code_hash(object::id(binding), object::id(human), code);
        let proof = LinkProof {
            domain: b"fractalmind.channel-link.v1", org_id: binding.org_id, binding_id: object::id(binding), binding_version: binding.version,
            membership_id: binding.membership_id, membership_version: binding.membership_version,
            code_hash, account_tag, expires_at_ms,
        };
        assert!(signed_by(&proof, &host_signature, &host::membership_public_key(member)), E_PROOF);
        confirm(binding, org, human, grant, code_hash, account_tag, expires_at_ms, actions, clock, ctx)
    }
    fun signed_by(proof: &LinkProof, signature: &vector<u8>, key: &vector<u8>): bool {
        signature.length() == 64 && ed25519::ed25519_verify(signature, key, &bcs::to_bytes(proof))
    }
    fun confirm(
        binding: &mut ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        code_hash: vector<u8>, account_tag: vector<u8>, expires_at_ms: u64, actions: vector<String>, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        identity::assert_can(human, grant, org, identity::manage_hosts_action(), clock, ctx);
        assert!(account_tag.length() == 32, E_INPUT);
        assert_actions(&actions);
        let now = clock::timestamp_ms(clock);
        assert!(now < expires_at_ms && expires_at_ms - now <= MAX_CODE_TTL_MS, E_EXPIRED);
        assert!(!binding.used_codes.contains(code_hash), E_CONFLICT);
        // Unlink first: an account that changes hands should show in the history.
        assert!(!binding.accounts.contains(account_tag) && binding.links.length() < MAX_ACCOUNTS, E_CONFLICT);
        binding.used_codes.add(code_hash, true);
        let link = ChannelGrant {
            id: object::new(ctx), org_id: binding.org_id, binding_id: object::id(binding), account_tag,
            human_id: object::id(human), human_generation: identity::generation(human), actions,
            version: 1, revoked: false, approved_device: ctx.sender(), approved_grant: object::id(grant), created_at_ms: now,
        };
        let id = object::id(&link);
        binding.accounts.add(account_tag, id);
        binding.links.push_back(id);
        grant_changed(&link, clock);
        transfer::share_object(link);
        id
    }
    /// Needs neither the Host nor the account.
    public fun unlink(
        link: &mut ChannelGrant, binding: &mut ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        expected_version: u64, clock: &Clock, ctx: &TxContext,
    ) {
        identity::assert_can(human, grant, org, identity::manage_hosts_action(), clock, ctx);
        assert!(link.org_id == object::id(org) && link.binding_id == object::id(binding), E_SCOPE);
        assert!(!link.revoked, E_REVOKED);
        assert!(link.version == expected_version, E_VERSION);
        link.revoked = true;
        link.version = link.version + 1;
        let id = object::id(link);
        assert!(binding.accounts.remove(link.account_tag) == id, E_CONFLICT);
        let (found, at) = binding.links.index_of(&id);
        assert!(found, E_CONFLICT);
        binding.links.swap_remove(at);
        grant_changed(link, clock);
    }

    // ===== What a message needs =====

    /// Every condition on a request that came in through a chat: the channel is
    /// on, this Host runs it, the account is linked now, its person is still
    /// the same identity, and the action is one a chat may ask for. A Host
    /// checks the same off the chain before it passes a message on.
    public fun assert_chat(
        link: &ChannelGrant, binding: &ChannelBinding, org: &Organization, human: &HumanIdentity,
        member: &HostMembership, coordinator: &CoordinatorBinding,
        account_tag: vector<u8>, action: String, clock: &Clock, ctx: &TxContext,
    ) {
        serving(binding, org, member, coordinator, clock);
        assert!(ctx.sender() == binding.host_address, E_SCOPE);
        assert!(link.binding_id == object::id(binding) && link.account_tag == account_tag && link.human_id == object::id(human), E_SCOPE);
        assert!(!link.revoked && link.human_generation == identity::generation(human), E_REVOKED);
        assert!(link.actions.contains(&action), E_SCOPE);
    }
    fun serving(binding: &ChannelBinding, org: &Organization, member: &HostMembership, coordinator: &CoordinatorBinding, clock: &Clock) {
        host::assert_member(org, member, coordinator, clock);
        assert!(binding.org_id == object::id(org) && binding.membership_id == object::id(member), E_SCOPE);
        assert!(binding.membership_version == host::membership_version(member), E_VERSION);
        assert!(binding.enabled, E_REVOKED);
    }
    fun assert_actions(actions: &vector<String>) {
        assert!(actions.length() > 0 && actions.length() <= 5, E_INPUT);
        let mut i = 0;
        while (i < actions.length()) {
            assert!(chat_action(&actions[i]), E_INPUT);
            let mut j = 0;
            while (j < i) { assert!(actions[i] != actions[j], E_INPUT); j = j + 1; };
            i = i + 1;
        };
    }
    fun managing(binding: &ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, clock: &Clock, ctx: &TxContext) {
        identity::assert_can(human, grant, org, identity::manage_hosts_action(), clock, ctx);
        assert!(binding.org_id == object::id(org), E_SCOPE);
        assert!(binding.version == expected_version, E_VERSION);
    }
    fun updated(binding: &mut ChannelBinding, human: &HumanIdentity, grant: &DeviceGrant, clock: &Clock, ctx: &TxContext) {
        binding.version = binding.version + 1;
        binding.approved_human = object::id(human);
        binding.approved_device = ctx.sender();
        binding.approved_grant = object::id(grant);
        binding.updated_at_ms = clock::timestamp_ms(clock);
        binding_changed(binding);
    }
    fun binding_changed(b: &ChannelBinding) {
        event::emit(BindingChanged {
            binding_id: object::id(b), org_id: b.org_id, kind: b.kind, membership_id: b.membership_id, host_address: b.host_address,
            enabled: b.enabled, version: b.version, by_human: b.approved_human, at_ms: b.updated_at_ms,
        });
    }
    fun grant_changed(g: &ChannelGrant, clock: &Clock) {
        event::emit(GrantChanged {
            grant_id: object::id(g), binding_id: g.binding_id, org_id: g.org_id, human_id: g.human_id,
            version: g.version, revoked: g.revoked, at_ms: clock::timestamp_ms(clock),
        });
    }

    public fun link_code_hash(binding_id: ID, human_id: ID, code: vector<u8>): vector<u8> {
        hash::sha2_256(bcs::to_bytes(&LinkCode { domain: b"fractalmind.channel-code.v1", binding_id, human_id, code }))
    }
    public fun channels(directory: &Directory, org_id: ID): vector<ID> {
        if (directory.organizations.contains(org_id)) directory.organizations.borrow(org_id).all else vector[]
    }
    public fun binding_version(binding: &ChannelBinding): u64 { binding.version }
    public fun binding_host(binding: &ChannelBinding): address { binding.host_address }
    public fun binding_enabled(binding: &ChannelBinding): bool { binding.enabled }
    public fun links(binding: &ChannelBinding): vector<ID> { binding.links }
    public fun grant_version(link: &ChannelGrant): u64 { link.version }
    public fun grant_revoked(link: &ChannelGrant): bool { link.revoked }

    #[test_only]
    public fun init_for_testing(ctx: &mut TxContext) { init(ctx) }
    /// Everything but the Host's signature, which has its own test.
    #[test_only]
    public fun link_unsigned_for_testing(
        binding: &mut ChannelBinding, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        code: vector<u8>, account_tag: vector<u8>, expires_at_ms: u64, actions: vector<String>, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        let code_hash = link_code_hash(object::id(binding), object::id(human), code);
        confirm(binding, org, human, grant, code_hash, account_tag, expires_at_ms, actions, clock, ctx)
    }
    #[test_only]
    public fun proof_holds_for_testing(
        org_id: ID, binding_id: ID, binding_version: u64, membership_id: ID, membership_version: u64,
        code_hash: vector<u8>, account_tag: vector<u8>, expires_at_ms: u64, signature: vector<u8>, key: vector<u8>,
    ): bool {
        signed_by(&LinkProof { domain: b"fractalmind.channel-link.v1", org_id, binding_id, binding_version, membership_id, membership_version, code_hash, account_tag, expires_at_ms }, &signature, &key)
    }
}
