#[test_only]
module fractalmind_direct::direct_agent_tests {
    use sui::test_scenario::{Self as ts, Scenario};
    use sui::object::{Self, ID};
    use sui::clock::{Self, Clock};
    use std::string;
    use std::option::{Self, Option};
    use fractalmind_protocol::identity_tests;
    use fractalmind_protocol::identity::{Self, HumanIdentity, DeviceGrant};
    use fractalmind_protocol::organization::Organization;
    use fractalmind_protocol::host::{Self, HostMembership, CoordinatorBinding, ManagedAgent};
    use fractalmind_protocol::remote_authority::RemoteCapability;
    use fractalmind_protocol::node_execution::{Self as execution, CommandExecution};
    use fractalmind_direct::direct_agent::{Self as direct, StandingPermission, Message, Approval};
    use fractalmind_okr::okr::{Self, Okr};

    fun bytes(n: u8): vector<u8> { vector[n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n] }
    fun body(): vector<u8> { let mut out = b"FME1"; vector::append(&mut out, bytes(0)); out }
    #[test]
    #[expected_failure(abort_code = 9701, location = fractalmind_protocol::execution_extension)]
    fun another_package_cannot_replace_registered_direct_source() {
        let mut s = setup(true);
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s);
        let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s);
        fractalmind_protocol::execution_extension::register_source(&mut org, &human, &grant, 0, &fractalmind_protocol::extension_attack::seal(), &c, ts::ctx(&mut s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9701, location = fractalmind_protocol::execution_extension)]
    fun another_package_cannot_mint_execution_witness_for_valid_capability() {
        let s = setup(true);
        let cap = ts::take_shared<RemoteCapability>(&s); let permission = ts::take_shared<StandingPermission>(&s);
        let witness = fractalmind_protocol::execution_extension::witness(&cap, &fractalmind_protocol::extension_attack::seal(), object::id(&permission), 1, 0, bytes(8));
        witness;
        ts::return_shared(permission); ts::return_shared(cap); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9701, location = fractalmind_protocol::execution_extension)]
    fun another_package_cannot_mutate_okr_directory() {
        let mut s = setup(true); activate(&mut s);
        let mut org = ts::take_shared<Organization>(&s);
        fractalmind_protocol::execution_extension::put_org_field(&mut org, 1, &fractalmind_protocol::extension_attack::seal(), b"okr-index", bytes(0));
        ts::return_shared(org); ts::end(s);
    }
    fun setup(control: bool): Scenario {
        let mut s = identity_tests::setup();
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s);
        let grant = ts::take_shared<DeviceGrant>(&s); let mut c = ts::take_shared<Clock>(&s);
        clock::set_for_testing(&mut c, 1);
        host::create_coordinator_binding(&mut org, &human, &grant, bytes(9), string::utf8(b"https://unit.invalid"), &c, ts::ctx(&mut s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(&mut s, @0xA);
        let mut org = ts::take_shared<Organization>(&s); let c = ts::take_shared<Clock>(&s); let binding = ts::take_shared<CoordinatorBinding>(&s);
        // This fixture establishes admitted state, not a proof of invitation
        // signatures or physical Host consent. Those require live integration.
        host::admitted_member_for_testing(&mut org, &binding, bytes(5), &c, ts::ctx(&mut s));
        ts::return_shared(binding); ts::return_shared(c); ts::return_shared(org);
        ts::next_tx(&mut s, @0xA);
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s);
        let c = ts::take_shared<Clock>(&s); let binding = ts::take_shared<CoordinatorBinding>(&s); let member = ts::take_shared<HostMembership>(&s);
        host::import_agent(&mut org, &human, &grant, &member, &binding, string::utf8(b"native-fixture"), string::utf8(b"bounded-process-v1"), bytes(7), false, &c, ts::ctx(&mut s));
        ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(&mut s, @0xA);
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s);
        let c = ts::take_shared<Clock>(&s); let binding = ts::take_shared<CoordinatorBinding>(&s); let member = ts::take_shared<HostMembership>(&s); let mut managed = ts::take_shared<ManagedAgent>(&s);
        if (control) host::confirm_reviewed_control_for_testing(&mut org, &human, &grant, &member, &binding, &mut managed, 1, bytes(7), &c, ts::ctx(&mut s));
        direct::create_permission(&mut org, &human, &grant, &member, &binding, &managed,
            vector[string::utf8(b"ask"), string::utf8(b"status"), string::utf8(b"file.read"), string::utf8(b"file.write")], bytes(8), 3, 6, 1000, 1, body(), &c, ts::ctx(&mut s));
        ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(&mut s, @0xA);
        let org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s);
        let c = ts::take_shared<Clock>(&s); let binding = ts::take_shared<CoordinatorBinding>(&s); let member = ts::take_shared<HostMembership>(&s); let managed = ts::take_shared<ManagedAgent>(&s); let permission = ts::take_shared<StandingPermission>(&s);
        direct::issue_capability(&permission, &org, &human, &grant, &member, &binding, &managed, 1, 1000, &c, ts::ctx(&mut s));
        ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(&mut s, @0xA); s
    }
    fun message(s: &mut Scenario, token: vector<u8>, action: vector<u8>, amount: u64, boundary: u8): ID {
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let mut permission = ts::take_shared<StandingPermission>(s);
        let version = direct::version(&permission);
        let id = direct::create_message(&mut permission, &mut org, &human, &grant, &member, &binding, &managed, version, string::utf8(b"conversation"), string::utf8(token), string::utf8(action), bytes(boundary), amount, bytes(9), 500, 1, body(), &c, ts::ctx(s));
        ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA); id
    }
    fun prepare(s: &mut Scenario, message_id: ID, hash: u8, approved: bool): ID {
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let mut permission = ts::take_shared<StandingPermission>(s);
        let message = ts::take_immutable_by_id<Message>(s, message_id); let mut cap = ts::take_shared<RemoteCapability>(s);
        if (approved) {
            let mut approval = ts::take_shared<Approval>(s);
            direct::prepare_approved_message(&mut permission, &mut approval, &message, &mut cap, &mut org, &human, &grant, &grant, &member, &binding, &managed,
                string::utf8(vector[hash + 65]), string::utf8(vector[hash + 65]), string::utf8(vector[hash + 65]), bytes(hash), 1, 500, &c, ts::ctx(s));
            assert!(direct::approval_state(&approval) == 3, 0); ts::return_shared(approval);
        } else direct::prepare_message(&mut permission, &message, &mut cap, &mut org, &human, &grant, &member, &binding, &managed,
                string::utf8(vector[hash + 65]), string::utf8(vector[hash + 65]), string::utf8(vector[hash + 65]), bytes(hash), 1, 500, &c, ts::ctx(s));
        let id = *option::borrow(&execution::execution_id(&cap, bytes(hash)));
        ts::return_shared(cap); ts::return_immutable(message); ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA); id
    }
    fun check(s: &mut Scenario, spent: u64, reserved: u64, exception_spent: u64, exception_reserved: u64) {
        let p = ts::take_shared<StandingPermission>(s);
        let (a, b, c, d) = direct::budget_totals(&p);
        assert!(a == spent && b == reserved && c == exception_spent && d == exception_reserved, 0); ts::return_shared(p); ts::next_tx(s, @0xA);
    }
    fun update(s: &mut Scenario, limit: u64) {
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let mut permission = ts::take_shared<StandingPermission>(s);
        let v = direct::version(&permission);
        direct::update_permission(&mut permission, &mut org, &human, &grant, &member, &binding, &managed, v,
            vector[string::utf8(b"file.write"), string::utf8(b"status")], bytes(8), if (limit < 3) limit else 3, limit, 1000, 1, body(), &c, ts::ctx(s));
        assert!(direct::version(&permission) == v + 1, 0);
        ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    fun approve(s: &mut Scenario, message_id: ID, decide: bool) {
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let mut permission = ts::take_shared<StandingPermission>(s); let msg = ts::take_immutable_by_id<Message>(s, message_id);
        direct::request_approval(&mut permission, &msg, &mut org, &human, &grant, &member, &binding, &managed, 1, body(), &c, ts::ctx(s));
        ts::return_immutable(msg); ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
        if (decide) {
            let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
            let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let permission = ts::take_shared<StandingPermission>(s); let msg = ts::take_immutable_by_id<Message>(s, message_id); let mut approval = ts::take_shared<Approval>(s);
            direct::decide_approval(&permission, &mut approval, &msg, &mut org, &human, &grant, &member, &binding, &managed, true, 1, body(), &c, ts::ctx(s));
            direct::issue_approved_capability(&permission, &approval, &msg, &org, &human, &grant, &grant, &member, &binding, &managed, &c, ts::ctx(s));
            ts::return_shared(approval); ts::return_immutable(msg); ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
            ts::next_tx(s, @0xA);
        };
    }
    fun begin(s: &mut Scenario, message_id: ID, run_id: ID, approved: bool) {
        ts::next_tx(s, identity::signing_address(&bytes(5)));
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let permission = ts::take_shared<StandingPermission>(s); let msg = ts::take_immutable_by_id<Message>(s, message_id); let cap = ts::take_shared<RemoteCapability>(s); let mut run = ts::take_shared_by_id<CommandExecution>(s, run_id);
        if (approved) {
            let approval = ts::take_shared<Approval>(s);
            direct::begin_approved_message(&permission, &approval, &msg, &mut run, &cap, &org, &human, &grant, &grant, &member, &binding, &managed, bytes(9), &c, ts::ctx(s));
            ts::return_shared(approval);
        } else direct::begin_message(&permission, &msg, &mut run, &cap, &org, &human, &grant, &member, &binding, &managed, bytes(9), &c, ts::ctx(s));
        ts::return_shared(run); ts::return_shared(cap); ts::return_immutable(msg); ts::return_shared(permission); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    fun finish(s: &mut Scenario, run_id: ID, state: u8, spent: u64) {
        ts::next_tx(s, identity::signing_address(&bytes(5)));
        let mut org = ts::take_shared<Organization>(s); let c = ts::take_shared<Clock>(s); let mut permission = ts::take_shared<StandingPermission>(s); let mut cap = ts::take_shared<RemoteCapability>(s); let mut run = ts::take_shared_by_id<CommandExecution>(s, run_id);
        direct::finish_message(&mut permission, &mut run, &mut cap, &mut org, state, 2, spent, 1, body(), &c, ts::ctx(s));
        ts::return_shared(run); ts::return_shared(cap); ts::return_shared(permission); ts::return_shared(c); ts::return_shared(org); ts::next_tx(s, @0xA);
    }
    fun activate(s: &mut Scenario) {
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s);
        okr::create_draft(&mut org, &human, &grant, string::utf8(b"protected"), 0, 1000, vector[0], vector[1], vector[1], vector[100], 1, body(), &c, ts::ctx(s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::next_tx(s, @0xA);
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s);
        let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let mut o = ts::take_shared<Okr>(s);
        okr::activate_reviewed_for_testing(&mut o, &mut org, &human, &grant, &member, &binding, &managed, 1, bytes(7), bytes(8), string::utf8(b"TOOL_CALLS"), 6, 1000, 0, 1, body(), &c, ts::ctx(s));
        let (protected, revision, complete) = fractalmind_protocol::execution_extension::direct_workspace_state(&org, object::id(&managed), host::membership_host_address(&member), bytes(7));
        assert!(protected && revision == 2 && complete, 0);
        let (protected, revision, complete) = fractalmind_protocol::execution_extension::direct_workspace_state(&org, object::id_from_address(@0xF), host::membership_host_address(&member), bytes(8));
        assert!(!protected && revision == 2 && complete, 0);
        let (protected, _, complete) = fractalmind_protocol::execution_extension::direct_workspace_state(&org, object::id_from_address(@0xF), host::membership_host_address(&member), bytes(7));
        assert!(protected && complete, 0);
        let (protected, _, complete) = fractalmind_protocol::execution_extension::direct_workspace_state(&org, object::id_from_address(@0xF), @0xF, bytes(7));
        assert!(!protected && complete, 0);
        ts::return_shared(o); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::next_tx(s, @0xA);
    }
    #[test]
    fun duplicate_returns_original_without_another_reservation() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8);
        let r = prepare(&mut s, m, 1, false); assert!(prepare(&mut s, m, 1, false) == r, 0); check(&mut s, 0, 3, 0, 0); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9605, location = fractalmind_direct::direct_agent)]
    fun pending_reservations_exhaust_standing_budget() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); prepare(&mut s, m, 1, false);
        let m = message(&mut s, b"two", b"file.write", 3, 8); prepare(&mut s, m, 2, false); check(&mut s, 0, 6, 0, 0);
        let m = message(&mut s, b"three", b"file.write", 1, 8); prepare(&mut s, m, 3, false); ts::end(s);
    }
    #[test]
    fun policy_change_preserves_reservations_and_historical_spend() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); let r = prepare(&mut s, m, 1, false);
        begin(&mut s, m, r, false); update(&mut s, 6); check(&mut s, 0, 3, 0, 0); finish(&mut s, r, 2, 2); check(&mut s, 2, 0, 0, 0);
        update(&mut s, 6); check(&mut s, 2, 0, 0, 0); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9607, location = fractalmind_direct::direct_agent)]
    fun policy_cannot_reduce_limit_below_inflight_reservation() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); prepare(&mut s, m, 1, false); update(&mut s, 2); ts::end(s);
    }
    #[test]
    fun unknown_result_retains_both_ledgers_and_blocks_handover() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); let r = prepare(&mut s, m, 1, false); begin(&mut s, m, r, false); finish(&mut s, r, 4, 0); check(&mut s, 0, 3, 0, 0);
        let org = ts::take_shared<Organization>(&s); let managed = ts::take_shared<ManagedAgent>(&s);
        assert!(host::unsettled_agent_controls(&org, object::id(&managed)) == 1, 0);
        ts::return_shared(managed); ts::return_shared(org); ts::end(s);
    }
    #[test]
    fun explicit_exception_settles_separately_and_never_expands_standing_permission() {
        let mut s = setup(true); let m = message(&mut s, b"exception", b"file.write", 5, 9); approve(&mut s, m, true);
        let r = prepare(&mut s, m, 1, true); assert!(prepare(&mut s, m, 1, true) == r, 0); check(&mut s, 0, 0, 0, 5);
        begin(&mut s, m, r, true); finish(&mut s, r, 2, 4); check(&mut s, 0, 0, 4, 0); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9606, location = fractalmind_direct::direct_agent)]
    fun approval_cannot_authorize_a_second_command() {
        let mut s = setup(true); let m = message(&mut s, b"exception", b"file.write", 5, 9); approve(&mut s, m, true); prepare(&mut s, m, 1, true); prepare(&mut s, m, 2, true); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9602, location = fractalmind_direct::direct_agent)]
    fun replaced_policy_invalidates_a_queued_message() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); let r = prepare(&mut s, m, 1, false); update(&mut s, 6); begin(&mut s, m, r, false); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9602, location = fractalmind_direct::direct_agent)]
    fun replaced_policy_invalidates_prior_approval() {
        let mut s = setup(true); let m = message(&mut s, b"exception", b"file.write", 5, 9); approve(&mut s, m, true); update(&mut s, 6); prepare(&mut s, m, 1, true); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9605, location = fractalmind_direct::direct_agent)]
    fun active_okr_protects_its_workspace_from_unapproved_writes() {
        let mut s = setup(true); activate(&mut s); let m = message(&mut s, b"one", b"file.write", 3, 8); prepare(&mut s, m, 1, false); ts::end(s);
    }
    #[test]
    fun active_okr_does_not_block_status_and_explicit_exception() {
        let mut s = setup(true); activate(&mut s); let m = message(&mut s, b"status", b"status", 0, 8); prepare(&mut s, m, 1, false);
        let m = message(&mut s, b"write", b"file.write", 3, 8); approve(&mut s, m, true); prepare(&mut s, m, 2, true); check(&mut s, 0, 0, 0, 3); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9312, location = fractalmind_protocol::node_execution)]
    fun generic_command_entry_cannot_bypass_direct_permission() {
        let mut s = setup(true);
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s);
        let binding = ts::take_shared<CoordinatorBinding>(&s); let member = ts::take_shared<HostMembership>(&s); let managed = ts::take_shared<ManagedAgent>(&s); let mut cap = ts::take_shared<RemoteCapability>(&s);
        execution::prepare_agent_command_v2(&mut cap, &mut org, &human, &grant, &member, &binding, &managed, string::utf8(b"direct.message"), string::utf8(b"direct"), string::utf8(b"c"), string::utf8(b"n"), string::utf8(b"i"), string::utf8(b"TOOL_CALLS"), 3, bytes(1), 1, 500, &c, ts::ctx(&mut s));
        ts::return_shared(cap); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9201, location = fractalmind_protocol::host)]
    fun observation_import_cannot_obtain_standing_execution_permission() { let s = setup(false); ts::end(s); }
    #[test]
    #[expected_failure(abort_code = 9608, location = fractalmind_direct::direct_agent)]
    fun one_message_cannot_reserve_two_different_commands() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8);
        prepare(&mut s, m, 1, false); prepare(&mut s, m, 2, false); ts::end(s);
    }
    #[test]
    fun revocation_does_not_prevent_refunding_an_original_queued_run() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); let r = prepare(&mut s, m, 1, false);
        let org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s); let mut p = ts::take_shared<StandingPermission>(&s);
        direct::revoke_permission(&mut p, &org, &human, &grant, 1, &c, ts::ctx(&mut s));
        ts::return_shared(p); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::next_tx(&mut s, @0xA);
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s); let mut p = ts::take_shared<StandingPermission>(&s); let mut cap = ts::take_shared<RemoteCapability>(&s); let mut run = ts::take_shared_by_id<CommandExecution>(&s, r);
        direct::request_stop(&mut p, &mut run, &mut cap, &mut org, &human, &grant, &c, ts::ctx(&mut s));
        assert!(execution::state(&run) == 5, 0); let (spent, reserved, _, _) = direct::budget_totals(&p); assert!(spent == 0 && reserved == 0, 0);
        let (_, reserved) = fractalmind_protocol::remote_authority::bound_budget(&cap); assert!(reserved == 0, 0);
        ts::return_shared(run); ts::return_shared(cap); ts::return_shared(p); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9604, location = fractalmind_direct::direct_agent)]
    fun message_reaches_exact_clock_expiry_before_any_start() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); let r = prepare(&mut s, m, 1, false);
        let mut c = ts::take_shared<Clock>(&s); clock::set_for_testing(&mut c, 500); ts::return_shared(c); ts::next_tx(&mut s, @0xA);
        begin(&mut s, m, r, false); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9602, location = fractalmind_direct::direct_agent)]
    fun changed_approving_device_grant_invalidates_one_off_start() {
        let mut s = setup(true); let m = message(&mut s, b"exception", b"file.write", 5, 9); approve(&mut s, m, true); let r = prepare(&mut s, m, 1, true);
        let human = ts::take_shared<HumanIdentity>(&s); let mut grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s);
        identity::update_root_device_keys(&human, &mut grant, 1, b"replacement keys", &c, ts::ctx(&mut s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::next_tx(&mut s, @0xA);
        begin(&mut s, m, r, true); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9602, location = fractalmind_direct::direct_agent)]
    fun changed_workspace_ownership_invalidates_prior_write_approval() {
        let mut s = setup(true); activate(&mut s); let m = message(&mut s, b"write", b"file.write", 3, 8); approve(&mut s, m, true);
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s); let mut o = ts::take_shared<Okr>(&s);
        okr::pause(&mut o, &mut org, &human, &grant, 2, 1, 1, body(), &c, ts::ctx(&mut s));
        let managed = ts::take_shared<ManagedAgent>(&s); let member = ts::take_shared<HostMembership>(&s);
        let (protected, revision, complete) = fractalmind_protocol::execution_extension::direct_workspace_state(&org, object::id(&managed), host::membership_host_address(&member), bytes(7));
        assert!(!protected && revision == 3 && complete, 0);
        ts::return_shared(member); ts::return_shared(managed); ts::return_shared(o); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::next_tx(&mut s, @0xA);
        prepare(&mut s, m, 1, true); ts::end(s);
    }
    // ---- A limit per day (#52) ----
    /// UTC in minutes from UTC-12.
    const UTC: u16 = 720;
    fun quota(s: &mut Scenario, limit: Option<u64>, zone: u16) {
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s); let mut p = ts::take_shared<StandingPermission>(s);
        let v = direct::version(&p); direct::set_daily_quota(&mut p, &org, &human, &grant, v, limit, zone, &c, ts::ctx(s)); assert!(direct::version(&p) == v + 1, 0);
        ts::return_shared(p); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::next_tx(s, @0xA);
    }
    /// A capability of the current version.
    fun capability(s: &mut Scenario): ID {
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let p = ts::take_shared<StandingPermission>(s);
        let v = direct::version(&p); direct::issue_capability(&p, &org, &human, &grant, &member, &binding, &managed, v, 1000, &c, ts::ctx(s));
        ts::return_shared(p); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        let effects = ts::next_tx(s, @0xA); let shared = ts::shared(&effects); assert!(vector::length(&shared) == 1, 0); *vector::borrow(&shared, 0)
    }
    fun run(s: &mut Scenario, token: vector<u8>, amount: u64, hash: u8, cap_id: ID): (ID, ID) {
        let message_id = message(s, token, if (amount == 0) b"ask" else b"file.write", amount, 8); (message_id, again(s, message_id, hash, cap_id))
    }
    fun again(s: &mut Scenario, message_id: ID, hash: u8, cap_id: ID): ID {
        let mut org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let mut p = ts::take_shared<StandingPermission>(s);
        let msg = ts::take_immutable_by_id<Message>(s, message_id); let mut cap = ts::take_shared_by_id<RemoteCapability>(s, cap_id);
        direct::prepare_message(&mut p, &msg, &mut cap, &mut org, &human, &grant, &member, &binding, &managed, string::utf8(vector[hash + 65]), string::utf8(vector[hash + 65]), string::utf8(vector[hash + 65]), bytes(hash), 1, 500, &c, ts::ctx(s));
        let id = *option::borrow(&execution::execution_id(&cap, bytes(hash)));
        ts::return_shared(cap); ts::return_immutable(msg); ts::return_shared(p); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA); id
    }
    fun start(s: &mut Scenario, message_id: ID, run_id: ID, cap_id: ID) {
        ts::next_tx(s, identity::signing_address(&bytes(5)));
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let binding = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared<HostMembership>(s); let managed = ts::take_shared<ManagedAgent>(s); let p = ts::take_shared<StandingPermission>(s);
        let msg = ts::take_immutable_by_id<Message>(s, message_id); let cap = ts::take_shared_by_id<RemoteCapability>(s, cap_id); let mut run = ts::take_shared_by_id<CommandExecution>(s, run_id);
        direct::begin_message(&p, &msg, &mut run, &cap, &org, &human, &grant, &member, &binding, &managed, bytes(9), &c, ts::ctx(s));
        ts::return_shared(run); ts::return_shared(cap); ts::return_immutable(msg); ts::return_shared(p); ts::return_shared(managed); ts::return_shared(member); ts::return_shared(binding); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    fun end(s: &mut Scenario, run_id: ID, cap_id: ID, spent: u64) {
        ts::next_tx(s, identity::signing_address(&bytes(5)));
        let mut org = ts::take_shared<Organization>(s); let c = ts::take_shared<Clock>(s); let mut p = ts::take_shared<StandingPermission>(s); let mut cap = ts::take_shared_by_id<RemoteCapability>(s, cap_id); let mut run = ts::take_shared_by_id<CommandExecution>(s, run_id);
        direct::finish_message(&mut p, &mut run, &mut cap, &mut org, 2, 2, spent, 1, body(), &c, ts::ctx(s));
        ts::return_shared(run); ts::return_shared(cap); ts::return_shared(p); ts::return_shared(c); ts::return_shared(org); ts::next_tx(s, @0xA);
    }
    fun next_day(s: &mut Scenario) { let mut p = ts::take_shared<StandingPermission>(s); direct::next_day_for_testing(&mut p); ts::return_shared(p); ts::next_tx(s, @0xA); }
    fun today(s: &mut Scenario, limit: u64, spent: u64) {
        let p = ts::take_shared<StandingPermission>(s); let c = ts::take_shared<Clock>(s);
        let q = option::destroy_some(direct::daily_quota(&p, &c)); assert!(direct::daily_limit(&q) == limit && direct::daily_spent(&q) == spent, 0);
        ts::return_shared(c); ts::return_shared(p); ts::next_tx(s, @0xA);
    }
    #[test]
    fun a_day_starts_at_midnight_of_its_own_zone() {
        let noon = 1798891200000; // 2027-01-02T12:00:00Z
        let utc = direct::day_for_testing(UTC, noon);
        assert!(direct::day_for_testing(UTC, noon + 43199999) == utc && direct::day_for_testing(UTC, noon + 43200000) == utc + 1, 0);
        // Shanghai, UTC+8: midnight is 16:00 UTC.
        let sh = UTC + 480;
        assert!(direct::day_for_testing(sh, noon + 14399999) == utc && direct::day_for_testing(sh, noon + 14400000) == utc + 1, 0);
        // The two ends, and the first millisecond there is.
        assert!(direct::day_for_testing(0, noon - 1) == utc - 1 && direct::day_for_testing(0, noon) == utc && direct::day_for_testing(1560, noon) == utc + 1 && direct::day_for_testing(0, 0) == 0, 0);
    }
    #[test]
    fun the_next_day_starts_again_but_the_total_limit_does_not() {
        let mut s = setup(true); quota(&mut s, option::some(3), UTC); let cap = capability(&mut s);
        let (m, r) = run(&mut s, b"one", 3, 1, cap); start(&mut s, m, r, cap); end(&mut s, r, cap, 2); today(&mut s, 3, 2); check(&mut s, 2, 0, 0, 0);
        next_day(&mut s); today(&mut s, 3, 0);
        let (m, r) = run(&mut s, b"two", 3, 2, cap); start(&mut s, m, r, cap); end(&mut s, r, cap, 3); today(&mut s, 3, 3); check(&mut s, 5, 0, 0, 0); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9605, location = fractalmind_direct::direct_agent)]
    fun spent_and_reserved_together_cannot_pass_the_day() {
        let mut s = setup(true); quota(&mut s, option::some(4), UTC); let cap = capability(&mut s);
        let (m, r) = run(&mut s, b"one", 2, 1, cap); start(&mut s, m, r, cap); end(&mut s, r, cap, 1);
        let (_, r) = run(&mut s, b"two", 2, 2, cap); let (_, _) = run(&mut s, b"three", 1, 3, cap); check(&mut s, 1, 3, 0, 0);
        // 1 spent, 3 reserved. The total limit of 6 would allow one more.
        r; run(&mut s, b"four", 1, 4, cap); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9605, location = fractalmind_direct::direct_agent)]
    fun work_still_running_over_midnight_counts_on_both_days() {
        let mut s = setup(true); quota(&mut s, option::some(3), UTC); let cap = capability(&mut s);
        run(&mut s, b"one", 3, 1, cap); next_day(&mut s); today(&mut s, 3, 0); run(&mut s, b"two", 1, 2, cap); ts::end(s);
    }
    #[test]
    fun work_finished_after_midnight_is_charged_once_to_the_new_day() {
        let mut s = setup(true); quota(&mut s, option::some(3), UTC); let cap = capability(&mut s);
        let (m, r) = run(&mut s, b"one", 3, 1, cap); start(&mut s, m, r, cap); next_day(&mut s); end(&mut s, r, cap, 2); today(&mut s, 3, 2); check(&mut s, 2, 0, 0, 0);
        run(&mut s, b"two", 1, 2, cap); ts::end(s);
    }
    #[test]
    fun a_retry_reserves_nothing_more_and_still_works_when_the_day_is_full() {
        let mut s = setup(true); quota(&mut s, option::some(3), UTC); let cap = capability(&mut s);
        let (m, r) = run(&mut s, b"one", 3, 1, cap); assert!(again(&mut s, m, 1, cap) == r, 0); check(&mut s, 0, 3, 0, 0); start(&mut s, m, r, cap); ts::end(s);
    }
    #[test]
    fun questions_are_not_limited_and_one_off_approvals_use_no_day() {
        let mut s = setup(true); quota(&mut s, option::some(0), UTC); let cap = capability(&mut s);
        let (m, r) = run(&mut s, b"ask", 0, 1, cap); start(&mut s, m, r, cap);
        // With nothing left today, a person can still approve one action.
        let m = message(&mut s, b"exception", b"file.write", 2, 8); approve(&mut s, m, false); today(&mut s, 0, 0); ts::end(s);
    }
    #[test]
    fun changing_limit_or_zone_keeps_what_was_spent_today() {
        let mut s = setup(true); quota(&mut s, option::some(4), UTC); let cap = capability(&mut s);
        let (m, r) = run(&mut s, b"one", 3, 1, cap); start(&mut s, m, r, cap); end(&mut s, r, cap, 3); today(&mut s, 4, 3);
        // UTC+14 is already on the next date; that does not open a new day.
        quota(&mut s, option::some(5), 1560); today(&mut s, 5, 3); quota(&mut s, option::some(1), 0); today(&mut s, 1, 3);
        quota(&mut s, option::none(), 0);
        let p = ts::take_shared<StandingPermission>(&s); let c = ts::take_shared<Clock>(&s); assert!(option::is_none(&direct::daily_quota(&p, &c)), 0); ts::return_shared(c); ts::return_shared(p); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9602, location = fractalmind_direct::direct_agent)]
    fun a_new_limit_ends_earlier_messages_and_capabilities() {
        let mut s = setup(true); let m = message(&mut s, b"one", b"file.write", 3, 8); quota(&mut s, option::some(6), UTC); prepare(&mut s, m, 1, false); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9602, location = fractalmind_direct::direct_agent)]
    fun a_new_limit_ends_earlier_approvals() {
        let mut s = setup(true); let m = message(&mut s, b"exception", b"file.write", 5, 9); approve(&mut s, m, true); quota(&mut s, option::some(6), UTC); prepare(&mut s, m, 1, true); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9610, location = fractalmind_direct::direct_agent)]
    fun the_host_does_not_start_a_run_reserved_past_the_day() {
        // What an earlier version of the package would leave behind.
        let mut s = setup(true); quota(&mut s, option::some(3), UTC); let cap = capability(&mut s); let (m, r) = run(&mut s, b"one", 3, 1, cap);
        let mut p = ts::take_shared<StandingPermission>(&s); direct::overfill_for_testing(&mut p); ts::return_shared(p); ts::next_tx(&mut s, @0xA);
        start(&mut s, m, r, cap); ts::end(s);
    }
    #[test]
    #[expected_failure(abort_code = 9601, location = fractalmind_direct::direct_agent)]
    fun a_daily_limit_above_the_total_is_refused() { let mut s = setup(true); quota(&mut s, option::some(7), UTC); ts::end(s); }
    #[test]
    #[expected_failure(abort_code = 9601, location = fractalmind_direct::direct_agent)]
    fun a_zone_that_does_not_exist_is_refused() { let mut s = setup(true); quota(&mut s, option::some(1), 1575); ts::end(s); }
}
