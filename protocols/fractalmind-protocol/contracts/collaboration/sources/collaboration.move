/// One Agent asking another Agent of the same organization for something a
/// person allowed in advance.
///
/// A person signs an AgentLink on a managing device: which instance may ask
/// which instance, in which role, for what, and how much. The Host of the
/// asking instance signs each AgentRequest. Only the Host of the asked instance
/// can start it, once, after every source below is checked again.
///
/// This package only calls public functions of the core protocol. It needs no
/// core upgrade and cannot issue, widen or spend a device's own capability.
/// Nothing here is private: links and requests are public chain objects. The
/// text of a request and of its answer is never stored, only its hash.
module fractalmind_collab::collaboration {
    use std::string::{Self, String};
    use sui::clock::{Self, Clock};
    use sui::event;
    use sui::table::{Self, Table};
    use fractalmind_protocol::organization::Organization;
    use fractalmind_protocol::identity::{Self, HumanIdentity, DeviceGrant};
    use fractalmind_protocol::host::{Self, HostMembership, CoordinatorBinding, ManagedAgent};

    const E_INPUT: u64 = 9801;
    const E_SCOPE: u64 = 9802;
    const E_VERSION: u64 = 9803;
    const E_EXPIRED: u64 = 9804;
    const E_REVOKED: u64 = 9805;
    const E_BUDGET: u64 = 9806;
    const E_CONFLICT: u64 = 9807;
    const E_STATE: u64 = 9808;
    const E_UNBOUNDED: u64 = 9809;

    const MAX_TTL_MS: u64 = 2592000000;
    const MAX_REQUEST_TTL_MS: u64 = 300000;
    const MAX_LINKS: u64 = 256;

    // The same numbers as a core CommandExecution.
    const QUEUED: u8 = 0;
    const RUNNING: u8 = 1;
    const SUCCEEDED: u8 = 2;
    const FAILED: u8 = 3;
    const NEEDS_CONFIRMATION: u8 = 4;
    const CANCELLED: u8 = 5;

    /// How the asking side chose the instance. A named instance that is offline
    /// is unreachable; nobody else is asked in its place.
    const BY_INSTANCE: u8 = 0;
    const BY_ROLE: u8 = 1;

    /// Live links per organization, so that a directory can be rebuilt from the
    /// chain alone.
    public struct Registry has key { id: UID, organizations: Table<ID, Links> }
    public struct Links has store { live: vector<ID>, pairs: Table<Pair, ID> }
    public struct Pair has copy, drop, store { from: ID, to: ID }

    /// The instance, and the exact membership and versions it was allowed under.
    public struct Party has copy, drop, store {
        managed_agent: ID, managed_version: u64,
        membership_id: ID, membership_version: u64, host_address: address,
    }
    public struct AgentLink has key {
        id: UID, org_id: ID, human_id: ID, human_generation: u64,
        from: Party, to: Party, to_workspace: vector<u8>,
        /// What the asked instance is to the asking one. A person wrote it; an
        /// Agent's own description of itself never reaches this field.
        role: String,
        version: u64, revoked: bool,
        actions: vector<String>, boundary_hash: vector<u8>,
        max_calls: u64, budget_limit: u64, spent: u64, reserved: u64,
        expires_at_ms: u64, approved_device: address, approved_grant: ID,
        requests: Table<String, ID>,
    }
    public struct AgentRequest has key {
        id: UID, org_id: ID, link_id: ID, link_version: u64,
        from: Party, to: Party, token: String, action: String,
        selected_by: u8, role: String,
        boundary_hash: vector<u8>, request_hash: vector<u8>,
        reserved: u64, spent: u64, settled: bool,
        state: u8, cursor: u64, stop_requested: bool,
        created_at_ms: u64, started_at_ms: u64, updated_at_ms: u64, expires_at_ms: u64,
        attempt_id: vector<u8>, result_hash: vector<u8>,
    }
    public struct LinkChanged has copy, drop { link_id: ID, org_id: ID, from: ID, to: ID, version: u64, revoked: bool }
    public struct RequestChanged has copy, drop {
        request_id: ID, link_id: ID, org_id: ID, from: ID, to: ID,
        selected_by: u8, state: u8, cursor: u64, updated_at_ms: u64,
    }

    fun init(ctx: &mut TxContext) {
        transfer::share_object(Registry { id: object::new(ctx), organizations: table::new(ctx) });
    }

    /// Asking, reading its state, and reading files. An Agent cannot make
    /// another Agent write: that still takes a command signed on a person's
    /// device.
    fun supported(action: &String): bool {
        *action == string::utf8(b"ask") || *action == string::utf8(b"status") || *action == string::utf8(b"file.read")
    }
    fun uses_tools(action: &String): bool { *action == string::utf8(b"file.read") }

    fun party(org: &Organization, member: &HostMembership, binding: &CoordinatorBinding, managed: &ManagedAgent, clock: &Clock): Party {
        host::assert_member(org, member, binding, clock);
        // Observed instances may neither ask nor be asked.
        host::assert_managed(org, member, managed, true);
        Party {
            managed_agent: object::id(managed), managed_version: host::managed_version(managed),
            membership_id: object::id(member), membership_version: host::membership_version(member),
            host_address: host::membership_host_address(member),
        }
    }
    /// Only a runtime whose Host enforces the limits may take another Agent's
    /// request. agent-manager-v1 delivers goals but cannot stop a tool call.
    fun assert_bounded(managed: &ManagedAgent) {
        assert!(host::managed_runtime(managed) == string::utf8(b"bounded-process-v1"), E_UNBOUNDED);
    }
    fun assert_terms(role: &String, actions: &vector<String>, boundary: &vector<u8>, max_calls: u64, limit: u64, expires: u64, clock: &Clock) {
        assert!(string::length(role) > 0 && string::length(role) <= 64, E_INPUT);
        assert!(actions.length() > 0 && actions.length() <= 3 && boundary.length() == 32, E_INPUT);
        assert!(max_calls <= 1000 && max_calls <= limit, E_INPUT);
        let mut i = 0;
        while (i < actions.length()) {
            assert!(supported(&actions[i]), E_INPUT);
            let mut j = 0;
            while (j < i) { assert!(actions[i] != actions[j], E_INPUT); j = j + 1; };
            i = i + 1;
        };
        let now = clock::timestamp_ms(clock);
        assert!(expires > now && expires - now <= MAX_TTL_MS, E_EXPIRED);
    }

    public fun create_link(
        registry: &mut Registry, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        from_member: &HostMembership, from_binding: &CoordinatorBinding, from_agent: &ManagedAgent,
        to_member: &HostMembership, to_binding: &CoordinatorBinding, to_agent: &ManagedAgent,
        role: String, actions: vector<String>, boundary_hash: vector<u8>,
        max_calls: u64, budget_limit: u64, expires_at_ms: u64, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        identity::assert_can(human, grant, org, identity::approve_action(), clock, ctx);
        let from = party(org, from_member, from_binding, from_agent, clock);
        let to = party(org, to_member, to_binding, to_agent, clock);
        assert!(from.managed_agent != to.managed_agent, E_INPUT);
        assert_bounded(to_agent);
        assert_terms(&role, &actions, &boundary_hash, max_calls, budget_limit, expires_at_ms, clock);
        let org_id = object::id(org);
        if (!registry.organizations.contains(org_id))
            registry.organizations.add(org_id, Links { live: vector[], pairs: table::new(ctx) });
        let links = registry.organizations.borrow_mut(org_id);
        let pair = Pair { from: from.managed_agent, to: to.managed_agent };
        // Change the existing link instead: a second one would hide its spend.
        assert!(!links.pairs.contains(pair) && links.live.length() < MAX_LINKS, E_CONFLICT);
        let link = AgentLink {
            id: object::new(ctx), org_id, human_id: object::id(human), human_generation: identity::generation(human),
            from, to, to_workspace: host::managed_workspace_hash(to_agent), role, version: 1, revoked: false,
            actions, boundary_hash, max_calls, budget_limit, spent: 0, reserved: 0, expires_at_ms,
            approved_device: ctx.sender(), approved_grant: object::id(grant), requests: table::new(ctx),
        };
        let id = object::id(&link);
        links.pairs.add(pair, id);
        links.live.push_back(id);
        link_changed(&link);
        transfer::share_object(link);
        id
    }
    /// New terms for the same two instances. What was already spent still counts.
    public fun update_link(
        registry: &mut Registry, link: &mut AgentLink, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        from_member: &HostMembership, from_binding: &CoordinatorBinding, from_agent: &ManagedAgent,
        to_member: &HostMembership, to_binding: &CoordinatorBinding, to_agent: &ManagedAgent,
        expected_version: u64, role: String, actions: vector<String>, boundary_hash: vector<u8>,
        max_calls: u64, budget_limit: u64, expires_at_ms: u64, clock: &Clock, ctx: &TxContext,
    ) {
        identity::assert_can(human, grant, org, identity::approve_action(), clock, ctx);
        let from = party(org, from_member, from_binding, from_agent, clock);
        let to = party(org, to_member, to_binding, to_agent, clock);
        assert!(link.org_id == object::id(org)
            && link.from.managed_agent == from.managed_agent && link.to.managed_agent == to.managed_agent, E_SCOPE);
        assert!(link.version == expected_version, E_VERSION);
        assert_bounded(to_agent);
        assert_terms(&role, &actions, &boundary_hash, max_calls, budget_limit, expires_at_ms, clock);
        assert!(link.spent <= budget_limit && link.reserved <= budget_limit - link.spent, E_BUDGET);
        if (link.revoked) {
            let links = registry.organizations.borrow_mut(link.org_id);
            assert!(links.live.length() < MAX_LINKS, E_CONFLICT);
            links.live.push_back(object::id(link));
        };
        link.from = from; link.to = to; link.to_workspace = host::managed_workspace_hash(to_agent);
        link.human_id = object::id(human); link.human_generation = identity::generation(human);
        link.role = role; link.actions = actions; link.boundary_hash = boundary_hash;
        link.max_calls = max_calls; link.budget_limit = budget_limit; link.expires_at_ms = expires_at_ms;
        link.approved_device = ctx.sender(); link.approved_grant = object::id(grant);
        link.version = link.version + 1; link.revoked = false;
        link_changed(link);
    }
    public fun revoke_link(
        registry: &mut Registry, link: &mut AgentLink, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        expected_version: u64, clock: &Clock, ctx: &TxContext,
    ) {
        identity::assert_can(human, grant, org, identity::approve_action(), clock, ctx);
        assert!(link.org_id == object::id(org), E_SCOPE);
        assert!(link.version == expected_version && !link.revoked, E_VERSION);
        link.revoked = true; link.version = link.version + 1;
        let id = object::id(link);
        let live = &mut registry.organizations.borrow_mut(link.org_id).live;
        let (found, at) = live.index_of(&id);
        assert!(found, E_CONFLICT);
        live.swap_remove(at);
        link_changed(link);
    }

    /// Everything a request rests on, read again each time it is used.
    fun assert_current(
        link: &AgentLink, org: &Organization, human: &HumanIdentity,
        from_member: &HostMembership, from_binding: &CoordinatorBinding, from_agent: &ManagedAgent,
        to_member: &HostMembership, to_binding: &CoordinatorBinding, to_agent: &ManagedAgent, clock: &Clock,
    ) {
        assert!(link.org_id == object::id(org) && link.human_id == object::id(human), E_SCOPE);
        assert!(!link.revoked && link.human_generation == identity::generation(human), E_REVOKED);
        assert!(clock::timestamp_ms(clock) < link.expires_at_ms, E_EXPIRED);
        assert!(link.from == party(org, from_member, from_binding, from_agent, clock)
            && link.to == party(org, to_member, to_binding, to_agent, clock)
            && link.to_workspace == host::managed_workspace_hash(to_agent), E_VERSION);
        assert_bounded(to_agent);
    }

    /// Sent by the Host of the asking instance. The transaction signature is
    /// that instance's signature on exactly this request.
    public fun create_request(
        link: &mut AgentLink, org: &Organization, human: &HumanIdentity,
        from_member: &HostMembership, from_binding: &CoordinatorBinding, from_agent: &ManagedAgent,
        to_member: &HostMembership, to_binding: &CoordinatorBinding, to_agent: &ManagedAgent,
        expected_version: u64, token: String, action: String, selected_by: u8,
        max_calls: u64, request_hash: vector<u8>, expires_at_ms: u64, clock: &Clock, ctx: &mut TxContext,
    ): ID {
        assert!(ctx.sender() == link.from.host_address, E_SCOPE);
        assert!(link.version == expected_version, E_VERSION);
        assert_current(link, org, human, from_member, from_binding, from_agent, to_member, to_binding, to_agent, clock);
        let now = clock::timestamp_ms(clock);
        assert!(string::length(&token) > 0 && string::length(&token) <= 64 && request_hash.length() == 32
            && (selected_by == BY_INSTANCE || selected_by == BY_ROLE), E_INPUT);
        assert!(link.actions.contains(&action), E_SCOPE);
        assert!(uses_tools(&action) == (max_calls > 0) && max_calls <= link.max_calls, E_BUDGET);
        assert!(max_calls <= link.budget_limit - link.spent - link.reserved, E_BUDGET);
        assert!(expires_at_ms > now && expires_at_ms - now <= MAX_REQUEST_TTL_MS && expires_at_ms <= link.expires_at_ms, E_EXPIRED);
        assert!(!link.requests.contains(token), E_CONFLICT);
        let request = AgentRequest {
            id: object::new(ctx), org_id: link.org_id, link_id: object::id(link), link_version: link.version,
            from: link.from, to: link.to, token, action, selected_by, role: link.role,
            boundary_hash: link.boundary_hash, request_hash, reserved: max_calls, spent: 0, settled: false,
            state: QUEUED, cursor: 1, stop_requested: false,
            created_at_ms: now, started_at_ms: 0, updated_at_ms: now, expires_at_ms,
            attempt_id: vector[], result_hash: vector[],
        };
        let id = object::id(&request);
        link.reserved = link.reserved + max_calls;
        link.requests.add(token, id);
        request_changed(&request);
        transfer::share_object(request);
        id
    }
    /// Sent by the Host of the asked instance, before it does anything.
    public fun begin_request(
        request: &mut AgentRequest, link: &AgentLink, org: &Organization, human: &HumanIdentity,
        from_member: &HostMembership, from_binding: &CoordinatorBinding, from_agent: &ManagedAgent,
        to_member: &HostMembership, to_binding: &CoordinatorBinding, to_agent: &ManagedAgent,
        attempt_id: vector<u8>, clock: &Clock, ctx: &TxContext,
    ) {
        assert!(ctx.sender() == request.to.host_address && request.link_id == object::id(link), E_SCOPE);
        assert!(request.link_version == link.version, E_VERSION);
        assert_current(link, org, human, from_member, from_binding, from_agent, to_member, to_binding, to_agent, clock);
        assert!(request.state == QUEUED && !request.stop_requested, E_STATE);
        assert!(clock::timestamp_ms(clock) < request.expires_at_ms, E_EXPIRED);
        assert!(attempt_id.length() == 32, E_INPUT);
        request.state = RUNNING; request.attempt_id = attempt_id;
        request.started_at_ms = clock::timestamp_ms(clock);
        advance(request, clock);
    }
    /// Recording what happened stays possible after the link ends; it starts
    /// nothing. An unknown outcome keeps its whole reservation.
    public fun finish_request(
        request: &mut AgentRequest, link: &mut AgentLink, final_state: u8, expected_cursor: u64,
        spent: u64, result_hash: vector<u8>, clock: &Clock, ctx: &TxContext,
    ) {
        assert!(ctx.sender() == request.to.host_address && request.link_id == object::id(link), E_SCOPE);
        assert!(request.state == RUNNING && request.cursor == expected_cursor, E_STATE);
        assert!(final_state == SUCCEEDED || final_state == FAILED || final_state == NEEDS_CONFIRMATION
            || (final_state == CANCELLED && request.stop_requested), E_STATE);
        assert!(result_hash.length() == 32, E_INPUT);
        request.result_hash = result_hash; request.state = final_state;
        if (final_state == NEEDS_CONFIRMATION) assert!(spent == 0, E_INPUT) else settle(request, link, spent);
        advance(request, clock);
    }
    /// The asking Host may take its own request back.
    public fun cancel_request(request: &mut AgentRequest, link: &mut AgentLink, clock: &Clock, ctx: &TxContext) {
        assert!(ctx.sender() == request.from.host_address && request.link_id == object::id(link), E_SCOPE);
        stop(request, link, clock);
    }
    /// A person may stop any request of their organization.
    public fun stop_request(
        request: &mut AgentRequest, link: &mut AgentLink, org: &Organization, human: &HumanIdentity, grant: &DeviceGrant,
        clock: &Clock, ctx: &TxContext,
    ) {
        identity::assert_can(human, grant, org, identity::operate_action(), clock, ctx);
        assert!(request.org_id == object::id(org) && request.link_id == object::id(link), E_SCOPE);
        stop(request, link, clock);
    }
    /// Gives back what an unanswered request had set aside. Anyone may send it:
    /// it can only release, and only after the request can no longer start.
    public fun release_expired(request: &mut AgentRequest, link: &mut AgentLink, clock: &Clock) {
        assert!(request.link_id == object::id(link), E_SCOPE);
        assert!(request.state == QUEUED && clock::timestamp_ms(clock) >= request.expires_at_ms, E_STATE);
        request.state = CANCELLED;
        settle(request, link, 0);
        advance(request, clock);
    }
    fun stop(request: &mut AgentRequest, link: &mut AgentLink, clock: &Clock) {
        assert!((request.state == QUEUED || request.state == RUNNING) && !request.stop_requested, E_STATE);
        request.stop_requested = true;
        if (request.state == QUEUED) { request.state = CANCELLED; settle(request, link, 0); };
        advance(request, clock);
    }
    fun settle(request: &mut AgentRequest, link: &mut AgentLink, spent: u64) {
        assert!(!request.settled && spent <= request.reserved && link.reserved >= request.reserved, E_BUDGET);
        link.reserved = link.reserved - request.reserved;
        link.spent = link.spent + spent;
        request.spent = spent; request.settled = true;
    }
    fun advance(request: &mut AgentRequest, clock: &Clock) {
        request.cursor = request.cursor + 1;
        request.updated_at_ms = clock::timestamp_ms(clock);
        request_changed(request);
    }
    fun request_changed(request: &AgentRequest) {
        event::emit(RequestChanged {
            request_id: object::id(request), link_id: request.link_id, org_id: request.org_id,
            from: request.from.managed_agent, to: request.to.managed_agent, selected_by: request.selected_by,
            state: request.state, cursor: request.cursor, updated_at_ms: request.updated_at_ms,
        });
    }
    fun link_changed(link: &AgentLink) {
        event::emit(LinkChanged {
            link_id: object::id(link), org_id: link.org_id, from: link.from.managed_agent, to: link.to.managed_agent,
            version: link.version, revoked: link.revoked,
        });
    }

    public fun live_links(registry: &Registry, org_id: ID): vector<ID> {
        if (registry.organizations.contains(org_id)) registry.organizations.borrow(org_id).live else vector[]
    }
    public fun link_version(link: &AgentLink): u64 { link.version }
    public fun link_budget(link: &AgentLink): (u64, u64, u64) { (link.budget_limit, link.spent, link.reserved) }
    public fun request_state(request: &AgentRequest): u8 { request.state }
    public fun request_cursor(request: &AgentRequest): u64 { request.cursor }
    public fun request_selected_by(request: &AgentRequest): u8 { request.selected_by }

    #[test_only]
    public fun init_for_testing(ctx: &mut TxContext) { init(ctx) }
}
