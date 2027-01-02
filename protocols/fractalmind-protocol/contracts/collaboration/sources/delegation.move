/// One organization hands a goal to another and takes the result back.
///
/// The same functions serve two organizations that do not know each other and
/// a parent with its child: nothing here asks how they are related. A person of
/// the offering organization offers, verifies, sends back, rejects and revokes.
/// A person of the receiving one accepts, declines, submits and gives up. Each
/// call checks that person's current device grant for their own organization;
/// neither side gets any right inside the other.
///
/// Only hashes are stored: of the terms, the result and the reasons. What they
/// stand for is exchanged outside the chain. The budget is a limit that both
/// sides agreed on. No coin moves.
///
/// A receiver may hand parts on. Their outcomes are counted in the delegation
/// they serve, so a part that failed cannot be submitted as complete.
module fractalmind_collab::delegation {
    use std::string::{Self, String};
    use sui::clock::{Self, Clock};
    use sui::event;
    use sui::table::{Self, Table};
    use sui::table_vec::{Self, TableVec};
    use fractalmind_protocol::organization::{Self, Organization};
    use fractalmind_protocol::identity::{Self, HumanIdentity, DeviceGrant};

    const E_INPUT: u64 = 9821;
    const E_SCOPE: u64 = 9822;
    const E_VERSION: u64 = 9823;
    const E_EXPIRED: u64 = 9824;
    const E_STATE: u64 = 9825;
    const E_BUDGET: u64 = 9826;
    const E_LOOP: u64 = 9827;
    const E_UNRESOLVED: u64 = 9828;
    const E_RESULT: u64 = 9829;

    const MAX_TTL_MS: u64 = 7776000000;
    /// Organizations in one chain, the first offerer included. The same number
    /// as the core's limit on nesting.
    const MAX_PATH: u64 = 8;

    const OFFERED: u8 = 0;
    const ACCEPTED: u8 = 1;
    const SUBMITTED: u8 = 2;
    const VERIFIED: u8 = 3;
    const REJECTED: u8 = 4;
    const REVOKED: u8 = 5;
    const EXPIRED: u8 = 6;
    const DECLINED: u8 = 7;
    const ABANDONED: u8 = 8;

    /// What the receiver says about its own result.
    const NOTHING: u8 = 0;
    const COMPLETE: u8 = 1;
    const INCOMPLETE: u8 = 2;

    /// Every delegation an organization sent or received, in order, so that
    /// both sides can find them from the chain alone.
    public struct Directory has key { id: UID, sent: Table<ID, TableVec<ID>>, received: Table<ID, TableVec<ID>> }
    public struct Actor has copy, drop, store { human_id: ID, device: address, grant_id: ID }
    public struct Delegation has key {
        id: UID, from_org: ID, to_org: ID,
        /// The delegation this one is a part of.
        parent: Option<ID>,
        /// Who it went through, from the first offerer to this receiver.
        path: vector<ID>,
        terms_hash: vector<u8>,
        budget_asset: String, budget_limit: u64, expires_at_ms: u64,
        state: u8, version: u64,
        /// 1 for the first submission that is asked for, one more after each
        /// return.
        round: u64,
        outcome: u8, result_hash: vector<u8>, spent: u64, reason_hash: vector<u8>,
        offered_by: Actor, accepted_by: Option<Actor>, submitted_by: Option<Actor>, decided_by: Option<Actor>,
        created_at_ms: u64, updated_at_ms: u64,
        parts: Table<ID, Part>,
        /// Set aside for open parts, plus what settled parts reported.
        allocated: u64,
        open_parts: u64,
        /// Parts that ended without a verified complete result and were not
        /// made good by a replacement.
        unresolved_parts: u64,
    }
    public struct Part has store { limit: u64, replaces: Option<ID>, settled: bool, succeeded: bool, replaced: bool }

    /// Enough to rebuild a whole chain without reading an object.
    public struct DelegationChanged has copy, drop {
        delegation_id: ID, from_org: ID, to_org: ID, parent: Option<ID>,
        state: u8, version: u64, round: u64, outcome: u8,
        terms_hash: vector<u8>, result_hash: vector<u8>, reason_hash: vector<u8>,
        budget_limit: u64, spent: u64, expires_at_ms: u64,
        open_parts: u64, unresolved_parts: u64,
        /// Empty when nobody acted: expiry and settling a part need no one.
        by_human: Option<ID>, at_ms: u64,
    }
    public struct PartSettled has copy, drop { delegation_id: ID, part_id: ID, replaces: Option<ID>, succeeded: bool, part_state: u8 }

    fun init(ctx: &mut TxContext) {
        transfer::share_object(Directory { id: object::new(ctx), sent: table::new(ctx), received: table::new(ctx) });
    }

    // ===== The offering organization =====

    public fun offer(
        directory: &mut Directory, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, to_org: &Organization,
        terms_hash: vector<u8>, budget_asset: String, budget_limit: u64, expires_at_ms: u64, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        let path = vector[object::id(from_org)];
        create(directory, from_org, human, grant, to_org, option::none(), path, terms_hash, budget_asset, budget_limit, expires_at_ms, clock, ctx)
    }
    /// Hands a part of an accepted delegation on. It ends no later and costs no
    /// more than what was accepted. `replaces` names a part that failed.
    public fun offer_part(
        whole: &mut Delegation, directory: &mut Directory, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, to_org: &Organization,
        expected_version: u64, replaces: Option<ID>,
        terms_hash: vector<u8>, budget_limit: u64, expires_at_ms: u64, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        assert!(whole.to_org == object::id(from_org), E_SCOPE);
        assert!(whole.version == expected_version, E_VERSION);
        assert!(whole.state == ACCEPTED, E_STATE);
        assert!(clock::timestamp_ms(clock) < whole.expires_at_ms && expires_at_ms <= whole.expires_at_ms, E_EXPIRED);
        assert!(budget_limit <= whole.budget_limit - whole.allocated, E_BUDGET);
        if (replaces.is_some()) {
            let old = replaces.borrow();
            assert!(whole.parts.contains(*old), E_SCOPE);
            let part = whole.parts.borrow_mut(*old);
            assert!(part.settled && !part.succeeded && !part.replaced, E_STATE);
            part.replaced = true;
        };
        let id = create(directory, from_org, human, grant, to_org, option::some(object::id(whole)), whole.path, terms_hash, whole.budget_asset, budget_limit, expires_at_ms, clock, ctx);
        whole.parts.add(id, Part { limit: budget_limit, replaces, settled: false, succeeded: false, replaced: false });
        whole.allocated = whole.allocated + budget_limit;
        whole.open_parts = whole.open_parts + 1;
        advance(whole, option::some(object::id(human)), clock);
        id
    }
    fun create(
        directory: &mut Directory, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, to_org: &Organization,
        parent: Option<ID>, mut path: vector<ID>,
        terms_hash: vector<u8>, budget_asset: String, budget_limit: u64, expires_at_ms: u64, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        identity::assert_can(human, grant, from_org, identity::approve_action(), clock, ctx);
        let (from, to) = (object::id(from_org), object::id(to_org));
        let now = clock::timestamp_ms(clock);
        assert!(organization::is_active(to_org), E_SCOPE);
        // Handing work back to someone it already went through hides who does it.
        assert!(!path.contains(&to) && path.length() < MAX_PATH, E_LOOP);
        assert!(terms_hash.length() == 32 && string::length(&budget_asset) > 0 && string::length(&budget_asset) <= 32, E_INPUT);
        assert!(expires_at_ms > now && expires_at_ms - now <= MAX_TTL_MS, E_EXPIRED);
        path.push_back(to);
        let delegation = Delegation {
            id: object::new(ctx), from_org: from, to_org: to, parent, path, terms_hash, budget_asset, budget_limit, expires_at_ms,
            state: OFFERED, version: 1, round: 1, outcome: NOTHING, result_hash: vector[], spent: 0, reason_hash: vector[],
            offered_by: actor(human, grant, ctx), accepted_by: option::none(), submitted_by: option::none(), decided_by: option::none(),
            created_at_ms: now, updated_at_ms: now, parts: table::new(ctx), allocated: 0, open_parts: 0, unresolved_parts: 0,
        };
        let id = object::id(&delegation);
        record(&mut directory.sent, from, id, ctx);
        record(&mut directory.received, to, id, ctx);
        changed(&delegation, option::some(object::id(human)));
        transfer::share_object(delegation);
        id
    }
    /// Takes exactly the result that is named. One that changed in between is
    /// not taken. Verifying an incomplete result keeps it incomplete.
    public fun verify(d: &mut Delegation, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, result_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        offerer(d, from_org, human, grant, expected_version, clock, ctx);
        assert!(d.state == SUBMITTED, E_STATE);
        assert!(d.result_hash == result_hash, E_RESULT);
        decide(d, VERIFIED, vector[], human, grant, clock, ctx);
    }
    /// Asks for another submission under the same terms.
    public fun send_back(d: &mut Delegation, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, reason_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        offerer(d, from_org, human, grant, expected_version, clock, ctx);
        assert!(d.state == SUBMITTED, E_STATE);
        assert!(reason_hash.length() == 32, E_INPUT);
        d.round = d.round + 1;
        decide(d, ACCEPTED, reason_hash, human, grant, clock, ctx);
    }
    public fun reject(d: &mut Delegation, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, reason_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        offerer(d, from_org, human, grant, expected_version, clock, ctx);
        assert!(d.state == SUBMITTED, E_STATE);
        assert!(reason_hash.length() == 32, E_INPUT);
        decide(d, REJECTED, reason_hash, human, grant, clock, ctx);
    }
    /// Possible until it is decided. Parts that were handed on are between the
    /// receiver and others, and end only when the receiver revokes them.
    public fun revoke(d: &mut Delegation, from_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, reason_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        offerer(d, from_org, human, grant, expected_version, clock, ctx);
        assert!(is_open(d), E_STATE);
        assert!(reason_hash.length() == 32, E_INPUT);
        decide(d, REVOKED, reason_hash, human, grant, clock, ctx);
    }

    // ===== The receiving organization =====

    /// The hash shows that the receiver has the terms it agrees to.
    public fun accept(d: &mut Delegation, to_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, terms_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        receiver(d, to_org, human, grant, identity::approve_action(), expected_version, clock, ctx);
        assert!(d.state == OFFERED, E_STATE);
        assert!(d.terms_hash == terms_hash, E_RESULT);
        d.state = ACCEPTED;
        d.accepted_by = option::some(actor(human, grant, ctx));
        advance(d, option::some(object::id(human)), clock);
    }
    public fun decline(d: &mut Delegation, to_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, reason_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        receiver(d, to_org, human, grant, identity::approve_action(), expected_version, clock, ctx);
        assert!(d.state == OFFERED, E_STATE);
        end_by_receiver(d, DECLINED, reason_hash, human, clock);
    }
    /// The work itself may be done by Agents, so a device that may operate is
    /// enough to hand it in. Complete means complete: every part has come back
    /// verified and complete, or was made good by one that did.
    public fun submit(d: &mut Delegation, to_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, outcome: u8, result_hash: vector<u8>, spent: u64, clock: &Clock, ctx: &TxContext) {
        receiver(d, to_org, human, grant, identity::operate_action(), expected_version, clock, ctx);
        assert!(d.state == ACCEPTED, E_STATE);
        assert!((outcome == COMPLETE || outcome == INCOMPLETE) && result_hash.length() == 32, E_INPUT);
        assert!(spent <= d.budget_limit, E_BUDGET);
        if (outcome == COMPLETE) assert!(d.open_parts == 0 && d.unresolved_parts == 0, E_UNRESOLVED);
        d.state = SUBMITTED; d.outcome = outcome; d.result_hash = result_hash; d.spent = spent; d.reason_hash = vector[];
        d.submitted_by = option::some(actor(human, grant, ctx));
        advance(d, option::some(object::id(human)), clock);
    }
    public fun abandon(d: &mut Delegation, to_org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, reason_hash: vector<u8>, clock: &Clock, ctx: &TxContext) {
        receiver(d, to_org, human, grant, identity::approve_action(), expected_version, clock, ctx);
        assert!(d.state == ACCEPTED || d.state == SUBMITTED, E_STATE);
        end_by_receiver(d, ABANDONED, reason_hash, human, clock);
    }

    // ===== Anyone: these only record what is already true =====

    public fun expire(d: &mut Delegation, clock: &Clock) {
        assert!(is_open(d), E_STATE);
        assert!(clock::timestamp_ms(clock) >= d.expires_at_ms, E_EXPIRED);
        d.state = EXPIRED;
        advance(d, option::none(), clock);
    }
    /// Carries the end of a part into the delegation it serves.
    public fun settle_part(whole: &mut Delegation, part: &Delegation, clock: &Clock) {
        let id = object::id(part);
        assert!(whole.parts.contains(id), E_SCOPE);
        assert!(is_open(whole) && !is_open(part), E_STATE);
        let succeeded = part.state == VERIFIED && part.outcome == COMPLETE;
        let row = whole.parts.borrow_mut(id);
        assert!(!row.settled, E_STATE);
        row.settled = true; row.succeeded = succeeded;
        let (limit, replaces) = (row.limit, row.replaces);
        // A replacement answers for the part it replaces, which is already
        // counted: success clears that count, another failure leaves it.
        let counted = replaces.is_some();
        whole.allocated = whole.allocated - limit + part.spent;
        whole.open_parts = whole.open_parts - 1;
        if (succeeded && counted) whole.unresolved_parts = whole.unresolved_parts - 1;
        if (!succeeded && !counted) whole.unresolved_parts = whole.unresolved_parts + 1;
        event::emit(PartSettled { delegation_id: object::id(whole), part_id: id, replaces, succeeded, part_state: part.state });
        advance(whole, option::none(), clock);
    }

    // ===== Shared checks =====

    fun offerer(d: &Delegation, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, expected_version: u64, clock: &Clock, ctx: &TxContext) {
        identity::assert_can(human, grant, org, identity::approve_action(), clock, ctx);
        assert!(d.from_org == object::id(org), E_SCOPE);
        live(d, expected_version, clock);
    }
    fun receiver(d: &Delegation, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant, action: u8, expected_version: u64, clock: &Clock, ctx: &TxContext) {
        identity::assert_can(human, grant, org, action, clock, ctx);
        assert!(d.to_org == object::id(org), E_SCOPE);
        live(d, expected_version, clock);
    }
    fun live(d: &Delegation, expected_version: u64, clock: &Clock) {
        assert!(d.version == expected_version, E_VERSION);
        assert!(clock::timestamp_ms(clock) < d.expires_at_ms, E_EXPIRED);
    }
    fun actor(human: &HumanIdentity, grant: &DeviceGrant, ctx: &TxContext): Actor {
        Actor { human_id: object::id(human), device: ctx.sender(), grant_id: object::id(grant) }
    }
    fun decide(d: &mut Delegation, state: u8, reason_hash: vector<u8>, human: &HumanIdentity, grant: &DeviceGrant, clock: &Clock, ctx: &TxContext) {
        d.state = state; d.reason_hash = reason_hash;
        d.decided_by = option::some(actor(human, grant, ctx));
        advance(d, option::some(object::id(human)), clock);
    }
    fun end_by_receiver(d: &mut Delegation, state: u8, reason_hash: vector<u8>, human: &HumanIdentity, clock: &Clock) {
        assert!(reason_hash.length() == 32, E_INPUT);
        d.state = state; d.reason_hash = reason_hash;
        advance(d, option::some(object::id(human)), clock);
    }
    fun advance(d: &mut Delegation, by: Option<ID>, clock: &Clock) {
        d.version = d.version + 1;
        d.updated_at_ms = clock::timestamp_ms(clock);
        changed(d, by);
    }
    fun changed(d: &Delegation, by_human: Option<ID>) {
        event::emit(DelegationChanged {
            delegation_id: object::id(d), from_org: d.from_org, to_org: d.to_org, parent: d.parent,
            state: d.state, version: d.version, round: d.round, outcome: d.outcome,
            terms_hash: d.terms_hash, result_hash: d.result_hash, reason_hash: d.reason_hash,
            budget_limit: d.budget_limit, spent: d.spent, expires_at_ms: d.expires_at_ms,
            open_parts: d.open_parts, unresolved_parts: d.unresolved_parts, by_human, at_ms: d.updated_at_ms,
        });
    }
    fun record(rows: &mut Table<ID, TableVec<ID>>, org: ID, id: ID, ctx: &mut TxContext) {
        if (!rows.contains(org)) rows.add(org, table_vec::empty(ctx));
        rows.borrow_mut(org).push_back(id);
    }

    public fun is_open(d: &Delegation): bool { d.state == OFFERED || d.state == ACCEPTED || d.state == SUBMITTED }
    public fun state(d: &Delegation): u8 { d.state }
    public fun version(d: &Delegation): u64 { d.version }
    public fun round(d: &Delegation): u64 { d.round }
    public fun outcome(d: &Delegation): u8 { d.outcome }
    public fun parts(d: &Delegation): (u64, u64, u64) { (d.open_parts, d.unresolved_parts, d.allocated) }
    public fun path(d: &Delegation): vector<ID> { d.path }
    public fun sent_count(directory: &Directory, org: ID): u64 { if (directory.sent.contains(org)) directory.sent.borrow(org).length() else 0 }
    public fun received_count(directory: &Directory, org: ID): u64 { if (directory.received.contains(org)) directory.received.borrow(org).length() else 0 }

    #[test_only]
    public fun init_for_testing(ctx: &mut TxContext) { init(ctx) }
}
