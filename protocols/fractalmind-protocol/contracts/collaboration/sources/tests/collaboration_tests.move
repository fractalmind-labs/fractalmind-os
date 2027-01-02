#[test_only]
module fractalmind_collab::collaboration_tests {
    use sui::test_scenario::{Self as ts, Scenario};
    use sui::clock::{Self, Clock};
    use std::string::{Self, String};
    use fractalmind_protocol::identity_tests;
    use fractalmind_protocol::identity::{Self, HumanIdentity, DeviceGrant};
    use fractalmind_protocol::organization::Organization;
    use fractalmind_protocol::host::{Self, HostMembership, CoordinatorBinding, ManagedAgent};
    use fractalmind_collab::collaboration::{Self as collab, Registry, AgentLink, AgentRequest};

    /// Two Hosts of one organization, one controlled Agent on each. Admission
    /// signatures are proven elsewhere; this only tests the rules in this file.
    public struct Ids has copy, drop { from_member: ID, from_agent: ID, to_member: ID, to_agent: ID }

    fun bytes(n: u8): vector<u8> { vector[n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n] }
    fun from_host(): address { identity::signing_address(&bytes(5)) }
    fun to_host(): address { identity::signing_address(&bytes(6)) }
    fun text(value: vector<u8>): String { string::utf8(value) }

    fun admit(s: &mut Scenario, key: u8, runtime: vector<u8>, control: bool): (ID, ID) {
        let mut org = ts::take_shared<Organization>(s); let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s);
        host::admitted_member_for_testing(&mut org, &binding, bytes(key), &c, ts::ctx(s));
        ts::return_shared(binding); ts::return_shared(c); ts::return_shared(org);
        ts::next_tx(s, @0xA);
        let member_id = option::destroy_some(ts::most_recent_id_shared<HostMembership>());
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared_by_id<HostMembership>(s, member_id);
        let bounded = runtime == b"bounded-process-v1";
        let agent_id = host::import_agent(&mut org, &human, &grant, &member, &binding, text(b"instance"), text(runtime), bytes(7), control && !bounded, &c, ts::ctx(s));
        ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
        if (control && bounded) {
            let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
            let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared_by_id<HostMembership>(s, member_id);
            let mut agent = ts::take_shared_by_id<ManagedAgent>(s, agent_id);
            host::confirm_reviewed_control_for_testing(&mut org, &human, &grant, &member, &binding, &mut agent, 1, bytes(7), &c, ts::ctx(s));
            ts::return_shared(agent); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
            ts::next_tx(s, @0xA);
        };
        (member_id, agent_id)
    }
    fun setup(target_runtime: vector<u8>, target_control: bool): (Scenario, Ids) {
        let mut s = identity_tests::setup();
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s);
        let grant = ts::take_shared<DeviceGrant>(&s); let mut c = ts::take_shared<Clock>(&s);
        clock::set_for_testing(&mut c, 1);
        host::create_coordinator_binding(&mut org, &human, &grant, bytes(9), text(b"https://unit.invalid"), &c, ts::ctx(&mut s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        collab::init_for_testing(ts::ctx(&mut s));
        ts::next_tx(&mut s, @0xA);
        let (from_member, from_agent) = admit(&mut s, 5, b"agent-manager-v1", true);
        let (to_member, to_agent) = admit(&mut s, 6, target_runtime, target_control);
        (s, Ids { from_member, from_agent, to_member, to_agent })
    }
    fun link(s: &mut Scenario, ids: Ids) {
        let mut registry = ts::take_shared<Registry>(s); let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s);
        let fm = ts::take_shared_by_id<HostMembership>(s, ids.from_member); let fa = ts::take_shared_by_id<ManagedAgent>(s, ids.from_agent);
        let tm = ts::take_shared_by_id<HostMembership>(s, ids.to_member); let ta = ts::take_shared_by_id<ManagedAgent>(s, ids.to_agent);
        let id = collab::create_link(&mut registry, &org, &human, &grant, &fm, &binding, &fa, &tm, &binding, &ta,
            text(b"reviewer"), vector[text(b"ask"), text(b"file.read")], bytes(8), 2, 3, 1000, &c, ts::ctx(s));
        assert!(collab::live_links(&registry, object::id(&org)) == vector[id], 0);
        ts::return_shared(ta); ts::return_shared(tm); ts::return_shared(fa); ts::return_shared(fm); ts::return_shared(binding); ts::return_shared(c);
        ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::return_shared(registry);
        ts::next_tx(s, @0xA);
    }
    fun request(s: &mut Scenario, ids: Ids, sender: address, version: u64, token: vector<u8>, action: vector<u8>, calls: u64): ID {
        ts::next_tx(s, sender);
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s);
        let fm = ts::take_shared_by_id<HostMembership>(s, ids.from_member); let fa = ts::take_shared_by_id<ManagedAgent>(s, ids.from_agent);
        let tm = ts::take_shared_by_id<HostMembership>(s, ids.to_member); let ta = ts::take_shared_by_id<ManagedAgent>(s, ids.to_agent);
        let mut l = ts::take_shared<AgentLink>(s);
        let id = collab::create_request(&mut l, &org, &human, &fm, &binding, &fa, &tm, &binding, &ta, version, text(token), text(action), 1, calls, bytes(3), 500, &c, ts::ctx(s));
        ts::return_shared(l); ts::return_shared(ta); ts::return_shared(tm); ts::return_shared(fa); ts::return_shared(fm); ts::return_shared(binding); ts::return_shared(c);
        ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
        id
    }
    fun begin(s: &mut Scenario, ids: Ids, sender: address, request_id: ID) {
        ts::next_tx(s, sender);
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s);
        let fm = ts::take_shared_by_id<HostMembership>(s, ids.from_member); let fa = ts::take_shared_by_id<ManagedAgent>(s, ids.from_agent);
        let tm = ts::take_shared_by_id<HostMembership>(s, ids.to_member); let ta = ts::take_shared_by_id<ManagedAgent>(s, ids.to_agent);
        let l = ts::take_shared<AgentLink>(s); let mut r = ts::take_shared_by_id<AgentRequest>(s, request_id);
        collab::begin_request(&mut r, &l, &org, &human, &fm, &binding, &fa, &tm, &binding, &ta, bytes(4), &c, ts::ctx(s));
        ts::return_shared(r); ts::return_shared(l); ts::return_shared(ta); ts::return_shared(tm); ts::return_shared(fa); ts::return_shared(fm); ts::return_shared(binding); ts::return_shared(c);
        ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    fun finish(s: &mut Scenario, request_id: ID, state: u8, cursor: u64, spent: u64) {
        ts::next_tx(s, to_host());
        let c = ts::take_shared<Clock>(s); let mut l = ts::take_shared<AgentLink>(s); let mut r = ts::take_shared_by_id<AgentRequest>(s, request_id);
        collab::finish_request(&mut r, &mut l, state, cursor, spent, bytes(2), &c, ts::ctx(s));
        assert!(collab::request_state(&r) == state, 0);
        ts::return_shared(r); ts::return_shared(l); ts::return_shared(c);
        ts::next_tx(s, @0xA);
    }
    fun revoke(s: &mut Scenario) {
        let mut registry = ts::take_shared<Registry>(s); let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let mut l = ts::take_shared<AgentLink>(s);
        let version = collab::link_version(&l);
        collab::revoke_link(&mut registry, &mut l, &org, &human, &grant, version, &c, ts::ctx(s));
        assert!(collab::live_links(&registry, object::id(&org)).is_empty(), 0);
        ts::return_shared(l); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::return_shared(registry);
        ts::next_tx(s, @0xA);
    }
    fun budget(s: &mut Scenario, spent: u64, reserved: u64) {
        let l = ts::take_shared<AgentLink>(s);
        let (_, a, b) = collab::link_budget(&l);
        assert!(a == spent && b == reserved, 0);
        ts::return_shared(l); ts::next_tx(s, @0xA);
    }

    #[test]
    fun a_request_runs_once_and_settles_its_own_spend() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"file.read", 2); budget(&mut s, 0, 2);
        begin(&mut s, ids, to_host(), id);
        finish(&mut s, id, 2, 2, 1); budget(&mut s, 1, 0);
        // A question uses no tools, so it needs none of what is left.
        let id = request(&mut s, ids, from_host(), 1, b"two", b"ask", 0);
        begin(&mut s, ids, to_host(), id); finish(&mut s, id, 3, 2, 0); budget(&mut s, 1, 0);
        ts::end(s);
    }
    #[test]
    fun an_unknown_outcome_keeps_its_reservation() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"file.read", 2);
        begin(&mut s, ids, to_host(), id); finish(&mut s, id, 4, 2, 0); budget(&mut s, 0, 2);
        ts::end(s);
    }
    #[test]
    fun the_outcome_can_be_recorded_after_the_link_ends() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"file.read", 2);
        begin(&mut s, ids, to_host(), id); revoke(&mut s);
        finish(&mut s, id, 2, 2, 2); budget(&mut s, 2, 0);
        ts::end(s);
    }
    #[test]
    fun an_unanswered_request_gives_its_reservation_back() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"file.read", 2);
        ts::next_tx(&mut s, @0xBEEF);
        let mut c = ts::take_shared<Clock>(&s); clock::set_for_testing(&mut c, 500);
        let mut l = ts::take_shared<AgentLink>(&s); let mut r = ts::take_shared_by_id<AgentRequest>(&s, id);
        collab::release_expired(&mut r, &mut l, &c);
        assert!(collab::request_state(&r) == 5, 0);
        ts::return_shared(r); ts::return_shared(l); ts::return_shared(c); ts::next_tx(&mut s, @0xA);
        budget(&mut s, 0, 0); ts::end(s);
    }
    #[test]
    fun the_asking_host_can_take_a_request_back() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"file.read", 1);
        ts::next_tx(&mut s, from_host());
        let c = ts::take_shared<Clock>(&s); let mut l = ts::take_shared<AgentLink>(&s); let mut r = ts::take_shared_by_id<AgentRequest>(&s, id);
        collab::cancel_request(&mut r, &mut l, &c, ts::ctx(&mut s));
        assert!(collab::request_state(&r) == 5, 0);
        ts::return_shared(r); ts::return_shared(l); ts::return_shared(c); ts::next_tx(&mut s, @0xA);
        budget(&mut s, 0, 0); ts::end(s);
    }
    #[test, expected_failure(abort_code = 9802, location = fractalmind_collab::collaboration)]
    fun another_host_cannot_speak_for_the_asking_agent() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        request(&mut s, ids, to_host(), 1, b"one", b"ask", 0);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9802, location = fractalmind_collab::collaboration)]
    fun only_the_asked_host_can_start() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"ask", 0);
        begin(&mut s, ids, from_host(), id);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9803, location = fractalmind_collab::collaboration)]
    fun a_revoked_link_stops_a_waiting_request() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"ask", 0);
        revoke(&mut s);
        begin(&mut s, ids, to_host(), id);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9805, location = fractalmind_collab::collaboration)]
    fun a_revoked_link_takes_no_new_request() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids); revoke(&mut s);
        request(&mut s, ids, from_host(), 2, b"one", b"ask", 0);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9808, location = fractalmind_collab::collaboration)]
    fun a_request_starts_only_once() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        let id = request(&mut s, ids, from_host(), 1, b"one", b"ask", 0);
        begin(&mut s, ids, to_host(), id); begin(&mut s, ids, to_host(), id);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9807, location = fractalmind_collab::collaboration)]
    fun a_token_names_one_request() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        request(&mut s, ids, from_host(), 1, b"one", b"ask", 0);
        request(&mut s, ids, from_host(), 1, b"one", b"ask", 0);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9806, location = fractalmind_collab::collaboration)]
    fun waiting_requests_count_against_the_limit() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        request(&mut s, ids, from_host(), 1, b"one", b"file.read", 2);
        request(&mut s, ids, from_host(), 1, b"two", b"file.read", 2);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9802, location = fractalmind_collab::collaboration)]
    fun an_action_outside_the_link_is_refused() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids);
        request(&mut s, ids, from_host(), 1, b"one", b"status", 0);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9809, location = fractalmind_collab::collaboration)]
    fun an_unbounded_runtime_cannot_be_asked() {
        let (mut s, ids) = setup(b"agent-manager-v1", true); link(&mut s, ids);
        ts::end(s);
    }
    #[test, expected_failure]
    fun an_observed_instance_cannot_be_asked() {
        let (mut s, ids) = setup(b"bounded-process-v1", false); link(&mut s, ids);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9807, location = fractalmind_collab::collaboration)]
    fun two_instances_share_one_link() {
        let (mut s, ids) = setup(b"bounded-process-v1", true); link(&mut s, ids); link(&mut s, ids);
        ts::end(s);
    }
}
