#[test_only]
module fractalmind_collab::delegation_tests {
    use sui::test_scenario::{Self as ts, Scenario};
    use sui::clock::{Self, Clock};
    use std::string::{Self, String};
    use fractalmind_protocol::fractal;
    use fractalmind_protocol::organization::{Self, Organization, OrgAdminCap, ProtocolRegistry};
    use fractalmind_protocol::identity::{Self, IdentityRegistry, HumanIdentity, DeviceGrant};
    use fractalmind_collab::delegation::{Self, Delegation, Directory};

    const COMPLETE: u8 = 1;
    const INCOMPLETE: u8 = 2;

    /// A person with one device and the organization they lead.
    public struct Side has copy, drop { device: address, human: ID, grant: ID, org: ID }

    fun bytes(n: u8): vector<u8> { vector[n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n] }
    fun text(value: vector<u8>): String { string::utf8(value) }

    fun world(): Scenario {
        let mut s = ts::begin(@0xA);
        organization::create_and_share_registry(ts::ctx(&mut s));
        clock::share_for_testing(clock::create_for_testing(ts::ctx(&mut s)));
        delegation::init_for_testing(ts::ctx(&mut s));
        ts::next_tx(&mut s, @0xA);
        let mut protocol = ts::take_shared<ProtocolRegistry>(&s);
        identity::initialize_registry(&mut protocol, ts::ctx(&mut s));
        ts::return_shared(protocol);
        ts::next_tx(&mut s, @0xA);
        s
    }
    fun person(s: &mut Scenario, n: u8, device: address): (ID, ID) {
        ts::next_tx(s, identity::signing_address(&bytes(n)));
        let mut registry = ts::take_shared<IdentityRegistry>(s); let c = ts::take_shared<Clock>(s);
        identity::create_identity(&mut registry, text(b"localnet"), bytes(n), bytes(n + 1), b"backup", device, bytes(n + 2), b"keys", &c, ts::ctx(s));
        ts::return_shared(c); ts::return_shared(registry);
        ts::next_tx(s, device);
        (option::destroy_some(ts::most_recent_id_shared<HumanIdentity>()), option::destroy_some(ts::most_recent_id_shared<DeviceGrant>()))
    }
    fun side(s: &mut Scenario, n: u8, device: address, name: vector<u8>): Side {
        let (human_id, grant_id) = person(s, n, device);
        let mut protocol = ts::take_shared<ProtocolRegistry>(s); let mut human = ts::take_shared_by_id<HumanIdentity>(s, human_id);
        let grant = ts::take_shared_by_id<DeviceGrant>(s, grant_id); let c = ts::take_shared<Clock>(s);
        identity::create_organization(&mut protocol, &mut human, &grant, text(name), text(b""), &c, ts::ctx(s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(protocol);
        ts::next_tx(s, device);
        Side { device, human: human_id, grant: grant_id, org: option::destroy_some(ts::most_recent_id_shared<Organization>()) }
    }
    fun strangers(): (Scenario, Side, Side, Side) {
        let mut s = world();
        let a = side(&mut s, 11, @0xA1, b"OrgA"); let b = side(&mut s, 21, @0xB1, b"OrgB"); let c = side(&mut s, 31, @0xC1, b"OrgC");
        (s, a, b, c)
    }
    /// The same two sides, where the second organization is the first one's child.
    fun family(): (Scenario, Side, Side) {
        let mut s = world();
        let (ah, ag) = person(&mut s, 11, @0xA1);
        let (bh, bg) = person(&mut s, 21, @0xB1);
        ts::next_tx(&mut s, @0xA1);
        let mut protocol = ts::take_shared<ProtocolRegistry>(&s);
        organization::create_organization(&mut protocol, text(b"Parent"), text(b""), ts::ctx(&mut s));
        ts::return_shared(protocol);
        ts::next_tx(&mut s, @0xA1);
        let parent_id = option::destroy_some(ts::most_recent_id_shared<Organization>());
        let cap = ts::take_from_sender<OrgAdminCap>(&s);
        let mut protocol = ts::take_shared<ProtocolRegistry>(&s); let mut parent = ts::take_shared_by_id<Organization>(&s, parent_id);
        fractal::create_sub_organization(&cap, &mut protocol, &mut parent, text(b"Child"), text(b""), ts::ctx(&mut s));
        let mut human = ts::take_shared_by_id<HumanIdentity>(&s, ah); let grant = ts::take_shared_by_id<DeviceGrant>(&s, ag); let c = ts::take_shared<Clock>(&s);
        identity::migrate_organization(&mut human, &grant, &mut parent, cap, &c, ts::ctx(&mut s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(parent); ts::return_shared(protocol);
        ts::next_tx(&mut s, @0xA1);
        let child_id = option::destroy_some(ts::most_recent_id_shared<Organization>());
        let cap = ts::take_from_sender<OrgAdminCap>(&s); let mut child = ts::take_shared_by_id<Organization>(&s, child_id);
        organization::transfer_admin(cap, &mut child, @0xB1, ts::ctx(&mut s));
        ts::return_shared(child);
        ts::next_tx(&mut s, @0xB1);
        let cap = ts::take_from_sender<OrgAdminCap>(&s); let mut child = ts::take_shared_by_id<Organization>(&s, child_id);
        let mut human = ts::take_shared_by_id<HumanIdentity>(&s, bh); let grant = ts::take_shared_by_id<DeviceGrant>(&s, bg); let c = ts::take_shared<Clock>(&s);
        identity::migrate_organization(&mut human, &grant, &mut child, cap, &c, ts::ctx(&mut s));
        assert!(organization::parent_org(&child) == option::some(parent_id), 0);
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(child);
        ts::next_tx(&mut s, @0xB1);
        (s, Side { device: @0xA1, human: ah, grant: ag, org: parent_id }, Side { device: @0xB1, human: bh, grant: bg, org: child_id })
    }

    fun offer(s: &mut Scenario, from: Side, to: Side, expires: u64): ID {
        ts::next_tx(s, from.device);
        let mut directory = ts::take_shared<Directory>(s); let org = ts::take_shared_by_id<Organization>(s, from.org); let other = ts::take_shared_by_id<Organization>(s, to.org);
        let human = ts::take_shared_by_id<HumanIdentity>(s, from.human); let grant = ts::take_shared_by_id<DeviceGrant>(s, from.grant); let c = ts::take_shared<Clock>(s);
        let id = delegation::offer(&mut directory, &org, &human, &grant, &other, bytes(1), text(b"TOOL_CALLS"), 100, expires, &c, ts::ctx(s));
        assert!(delegation::sent_count(&directory, from.org) > 0 && delegation::received_count(&directory, to.org) > 0, 0);
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(other); ts::return_shared(org); ts::return_shared(directory);
        ts::next_tx(s, from.device);
        id
    }
    fun part(s: &mut Scenario, whole: ID, from: Side, to: Side, limit: u64, expires: u64, replaces: Option<ID>): ID {
        ts::next_tx(s, from.device);
        let mut d = ts::take_shared_by_id<Delegation>(s, whole);
        let mut directory = ts::take_shared<Directory>(s); let org = ts::take_shared_by_id<Organization>(s, from.org); let other = ts::take_shared_by_id<Organization>(s, to.org);
        let human = ts::take_shared_by_id<HumanIdentity>(s, from.human); let grant = ts::take_shared_by_id<DeviceGrant>(s, from.grant); let c = ts::take_shared<Clock>(s);
        let version = delegation::version(&d);
        let id = delegation::offer_part(&mut d, &mut directory, &org, &human, &grant, &other, version, replaces, bytes(1), limit, expires, &c, ts::ctx(s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(other); ts::return_shared(org); ts::return_shared(directory); ts::return_shared(d);
        ts::next_tx(s, from.device);
        id
    }
    const ACCEPT: u8 = 0;
    const DECLINE: u8 = 1;
    const SUBMIT: u8 = 2;
    const SUBMIT_INCOMPLETE: u8 = 3;
    const VERIFY: u8 = 4;
    const SEND_BACK: u8 = 5;
    const REJECT: u8 = 6;
    const REVOKE: u8 = 7;
    const ABANDON: u8 = 8;
    /// One call by one side, with that side's own organization and device.
    fun act(s: &mut Scenario, id: ID, by: Side, what: u8, hash: u8) {
        ts::next_tx(s, by.device);
        let mut d = ts::take_shared_by_id<Delegation>(s, id); let org = ts::take_shared_by_id<Organization>(s, by.org);
        let human = ts::take_shared_by_id<HumanIdentity>(s, by.human); let grant = ts::take_shared_by_id<DeviceGrant>(s, by.grant); let c = ts::take_shared<Clock>(s);
        let v = delegation::version(&d); let h = bytes(hash);
        if (what == ACCEPT) delegation::accept(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s))
        else if (what == DECLINE) delegation::decline(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s))
        else if (what == SUBMIT) delegation::submit(&mut d, &org, &human, &grant, v, COMPLETE, h, 10, &c, ts::ctx(s))
        else if (what == SUBMIT_INCOMPLETE) delegation::submit(&mut d, &org, &human, &grant, v, INCOMPLETE, h, 10, &c, ts::ctx(s))
        else if (what == VERIFY) delegation::verify(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s))
        else if (what == SEND_BACK) delegation::send_back(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s))
        else if (what == REJECT) delegation::reject(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s))
        else if (what == REVOKE) delegation::revoke(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s))
        else delegation::abandon(&mut d, &org, &human, &grant, v, h, &c, ts::ctx(s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::return_shared(d);
        ts::next_tx(s, by.device);
    }
    fun settle(s: &mut Scenario, whole: ID, part: ID) {
        ts::next_tx(s, @0xF);
        let mut d = ts::take_shared_by_id<Delegation>(s, whole); let p = ts::take_shared_by_id<Delegation>(s, part); let c = ts::take_shared<Clock>(s);
        delegation::settle_part(&mut d, &p, &c);
        ts::return_shared(c); ts::return_shared(p); ts::return_shared(d);
        ts::next_tx(s, @0xF);
    }
    fun set_time(s: &mut Scenario, at: u64) {
        let mut c = ts::take_shared<Clock>(s); clock::set_for_testing(&mut c, at); ts::return_shared(c);
        ts::next_tx(s, @0xF);
    }
    fun expire(s: &mut Scenario, id: ID) {
        ts::next_tx(s, @0xF);
        let mut d = ts::take_shared_by_id<Delegation>(s, id); let c = ts::take_shared<Clock>(s);
        delegation::expire(&mut d, &c);
        ts::return_shared(c); ts::return_shared(d);
        ts::next_tx(s, @0xF);
    }
    fun state(s: &Scenario, id: ID): u8 {
        let d = ts::take_shared_by_id<Delegation>(s, id); let out = delegation::state(&d); ts::return_shared(d); out
    }
    fun parts(s: &Scenario, id: ID): vector<u64> {
        let d = ts::take_shared_by_id<Delegation>(s, id); let (open, unresolved, allocated) = delegation::parts(&d); ts::return_shared(d);
        vector[open, unresolved, allocated]
    }

    /// Offer, accept, submit, return, submit again, verify; then a rejection, a
    /// revocation and a refusal. Written once for any two organizations.
    fun round_trip(s: &mut Scenario, a: Side, b: Side) {
        let id = offer(s, a, b, 1000);
        act(s, id, b, ACCEPT, 1);
        act(s, id, b, SUBMIT, 2);
        act(s, id, a, SEND_BACK, 3);
        assert!(state(s, id) == 1, 0);
        act(s, id, b, SUBMIT, 4);
        act(s, id, a, VERIFY, 4);
        assert!(state(s, id) == 3, 1);
        let id = offer(s, a, b, 1000);
        act(s, id, b, ACCEPT, 1); act(s, id, b, SUBMIT, 2); act(s, id, a, REJECT, 3);
        assert!(state(s, id) == 4, 2);
        let id = offer(s, a, b, 1000);
        act(s, id, b, ACCEPT, 1); act(s, id, a, REVOKE, 3);
        assert!(state(s, id) == 5, 3);
        let id = offer(s, a, b, 1000);
        act(s, id, b, DECLINE, 3);
        assert!(state(s, id) == 7, 4);
        let id = offer(s, a, b, 1000);
        act(s, id, b, ACCEPT, 1); act(s, id, b, ABANDON, 3);
        assert!(state(s, id) == 8, 5);
    }
    #[test]
    fun two_strangers_complete_a_round() { let (mut s, a, b, _) = strangers(); round_trip(&mut s, a, b); ts::end(s); }
    #[test]
    fun a_parent_and_its_child_use_the_same_calls() { let (mut s, a, b) = family(); round_trip(&mut s, a, b); round_trip(&mut s, b, a); ts::end(s); }

    fun offered(): (Scenario, Side, Side, Side, ID) { let (mut s, a, b, c) = strangers(); let id = offer(&mut s, a, b, 1000); (s, a, b, c, id) }
    fun accepted(): (Scenario, Side, Side, Side, ID) { let (mut s, a, b, c, id) = offered(); act(&mut s, id, b, ACCEPT, 1); (s, a, b, c, id) }
    fun submitted(): (Scenario, Side, Side, Side, ID) { let (mut s, a, b, c, id) = accepted(); act(&mut s, id, b, SUBMIT, 2); (s, a, b, c, id) }

    #[test, expected_failure(abort_code = 9822, location = fractalmind_collab::delegation)]
    fun a_third_organization_cannot_accept() { let (mut s, _, _, c, id) = offered(); act(&mut s, id, c, ACCEPT, 1); abort 0 }
    #[test, expected_failure(abort_code = 9822, location = fractalmind_collab::delegation)]
    fun a_third_organization_cannot_submit() { let (mut s, _, _, c, id) = accepted(); act(&mut s, id, c, SUBMIT, 2); abort 0 }
    #[test, expected_failure(abort_code = 9822, location = fractalmind_collab::delegation)]
    fun the_receiver_cannot_verify_its_own_result() { let (mut s, _, b, _, id) = submitted(); act(&mut s, id, b, VERIFY, 2); abort 0 }
    #[test, expected_failure(abort_code = 9822, location = fractalmind_collab::delegation)]
    fun the_offerer_cannot_accept_for_the_receiver() { let (mut s, a, _, _, id) = offered(); act(&mut s, id, a, ACCEPT, 1); abort 0 }
    #[test, expected_failure(abort_code = 9829, location = fractalmind_collab::delegation)]
    fun accepting_needs_the_terms() { let (mut s, _, b, _, id) = offered(); act(&mut s, id, b, ACCEPT, 9); abort 0 }
    #[test, expected_failure(abort_code = 9829, location = fractalmind_collab::delegation)]
    fun another_result_is_not_verified() { let (mut s, a, _, _, id) = submitted(); act(&mut s, id, a, VERIFY, 9); abort 0 }
    #[test, expected_failure(abort_code = 9825, location = fractalmind_collab::delegation)]
    fun nothing_is_submitted_after_revocation() { let (mut s, a, b, _, id) = accepted(); act(&mut s, id, a, REVOKE, 3); act(&mut s, id, b, SUBMIT, 2); abort 0 }
    #[test, expected_failure(abort_code = 9825, location = fractalmind_collab::delegation)]
    fun nothing_is_submitted_before_acceptance() { let (mut s, _, b, _, id) = offered(); act(&mut s, id, b, SUBMIT, 2); abort 0 }
    #[test, expected_failure(abort_code = 9825, location = fractalmind_collab::delegation)]
    fun a_rejected_result_stays_rejected() { let (mut s, a, _, _, id) = submitted(); act(&mut s, id, a, REJECT, 3); act(&mut s, id, a, VERIFY, 2); abort 0 }
    #[test, expected_failure(abort_code = 9824, location = fractalmind_collab::delegation)]
    fun nothing_is_verified_after_the_end() { let (mut s, a, _, _, id) = submitted(); set_time(&mut s, 1000); act(&mut s, id, a, VERIFY, 2); abort 0 }
    #[test, expected_failure(abort_code = 9824, location = fractalmind_collab::delegation)]
    fun expiry_waits_for_the_end() { let (mut s, _, _, _, id) = accepted(); expire(&mut s, id); abort 0 }
    #[test, expected_failure(abort_code = 9827, location = fractalmind_collab::delegation)]
    fun work_is_not_offered_to_oneself() { let (mut s, a, _, _) = strangers(); ts::next_tx(&mut s, a.device);
        let mut directory = ts::take_shared<Directory>(&s); let org = ts::take_shared_by_id<Organization>(&s, a.org);
        let human = ts::take_shared_by_id<HumanIdentity>(&s, a.human); let grant = ts::take_shared_by_id<DeviceGrant>(&s, a.grant); let c = ts::take_shared<Clock>(&s);
        delegation::offer(&mut directory, &org, &human, &grant, &org, bytes(1), text(b"TOOL_CALLS"), 100, 1000, &c, ts::ctx(&mut s));
        abort 0
    }
    /// The organization's own authority is read again at every step.
    #[test, expected_failure(abort_code = 9002, location = fractalmind_protocol::identity)]
    fun a_device_that_ran_out_decides_nothing() {
        let (mut s, a, b, _) = strangers();
        let id = offer(&mut s, a, b, 40 * 86400000);
        act(&mut s, id, b, ACCEPT, 1); act(&mut s, id, b, SUBMIT, 2);
        set_time(&mut s, 31 * 86400000);
        act(&mut s, id, a, VERIFY, 2); abort 0
    }
    #[test]
    fun anyone_may_record_expiry() { let (mut s, _, _, _, id) = accepted(); set_time(&mut s, 1000); expire(&mut s, id); assert!(state(&s, id) == 6, 0); ts::end(s); }

    // ===== A asks B, B asks C =====

    #[test]
    fun a_part_that_succeeds_lets_the_whole_be_complete() {
        let (mut s, a, b, c, whole) = accepted();
        let p = part(&mut s, whole, b, c, 60, 900, option::none());
        assert!(parts(&s, whole) == vector[1, 0, 60], 0);
        act(&mut s, p, c, ACCEPT, 1); act(&mut s, p, c, SUBMIT, 5); act(&mut s, p, b, VERIFY, 5);
        settle(&mut s, whole, p);
        assert!(parts(&s, whole) == vector[0, 0, 10], 1);
        act(&mut s, whole, b, SUBMIT, 6); act(&mut s, whole, a, VERIFY, 6);
        assert!(state(&s, whole) == 3, 2);
        ts::end(s);
    }
    fun failed_part(): (Scenario, Side, Side, Side, ID, ID) {
        let (mut s, a, b, c, whole) = accepted();
        let p = part(&mut s, whole, b, c, 60, 900, option::none());
        act(&mut s, p, c, ACCEPT, 1); act(&mut s, p, c, ABANDON, 3);
        (s, a, b, c, whole, p)
    }
    #[test, expected_failure(abort_code = 9828, location = fractalmind_collab::delegation)]
    fun a_failed_part_is_not_submitted_as_complete() {
        let (mut s, _, b, _, whole, p) = failed_part(); settle(&mut s, whole, p);
        act(&mut s, whole, b, SUBMIT, 6); abort 0
    }
    /// Leaving the failure unsettled does not hide it either.
    #[test, expected_failure(abort_code = 9828, location = fractalmind_collab::delegation)]
    fun an_unsettled_part_is_not_submitted_as_complete() { let (mut s, _, b, _, whole, _) = failed_part(); act(&mut s, whole, b, SUBMIT, 6); abort 0 }
    #[test, expected_failure(abort_code = 9828, location = fractalmind_collab::delegation)]
    fun verifying_an_incomplete_part_does_not_complete_it() {
        let (mut s, _, b, c, whole) = accepted();
        let p = part(&mut s, whole, b, c, 60, 900, option::none());
        act(&mut s, p, c, ACCEPT, 1); act(&mut s, p, c, SUBMIT_INCOMPLETE, 5); act(&mut s, p, b, VERIFY, 5);
        settle(&mut s, whole, p); act(&mut s, whole, b, SUBMIT, 6); abort 0
    }
    #[test]
    fun a_failed_part_shows_in_an_incomplete_result() {
        let (mut s, a, b, _, whole, p) = failed_part(); settle(&mut s, whole, p);
        act(&mut s, whole, b, SUBMIT_INCOMPLETE, 6);
        assert!(parts(&s, whole) == vector[0, 1, 0], 0);
        act(&mut s, whole, a, VERIFY, 6);
        let d = ts::take_shared_by_id<Delegation>(&s, whole); assert!(delegation::outcome(&d) == INCOMPLETE, 1); ts::return_shared(d);
        ts::end(s);
    }
    #[test]
    fun only_a_successful_replacement_makes_a_failure_good() {
        let (mut s, _, b, c, whole, p) = failed_part(); settle(&mut s, whole, p);
        let q = part(&mut s, whole, b, c, 60, 900, option::some(p));
        act(&mut s, q, c, DECLINE, 3); settle(&mut s, whole, q);
        assert!(parts(&s, whole) == vector[0, 1, 0], 0);
        let r = part(&mut s, whole, b, c, 60, 900, option::some(q));
        act(&mut s, r, c, ACCEPT, 1); act(&mut s, r, c, SUBMIT, 5); act(&mut s, r, b, VERIFY, 5); settle(&mut s, whole, r);
        assert!(parts(&s, whole) == vector[0, 0, 10], 1);
        act(&mut s, whole, b, SUBMIT, 6);
        ts::end(s);
    }
    #[test, expected_failure(abort_code = 9825, location = fractalmind_collab::delegation)]
    fun a_failure_is_replaced_once() {
        let (mut s, _, b, c, whole, p) = failed_part(); settle(&mut s, whole, p);
        part(&mut s, whole, b, c, 10, 900, option::some(p)); part(&mut s, whole, b, c, 10, 900, option::some(p)); abort 0
    }
    #[test, expected_failure(abort_code = 9826, location = fractalmind_collab::delegation)]
    fun parts_share_the_agreed_budget() { let (mut s, _, b, c, whole) = accepted(); part(&mut s, whole, b, c, 60, 900, option::none()); part(&mut s, whole, b, c, 41, 900, option::none()); abort 0 }
    #[test, expected_failure(abort_code = 9824, location = fractalmind_collab::delegation)]
    fun a_part_ends_no_later_than_the_whole() { let (mut s, _, b, c, whole) = accepted(); part(&mut s, whole, b, c, 10, 1001, option::none()); abort 0 }
    #[test, expected_failure(abort_code = 9827, location = fractalmind_collab::delegation)]
    fun work_does_not_come_back_to_who_asked() { let (mut s, a, b, _, whole) = accepted(); part(&mut s, whole, b, a, 10, 900, option::none()); abort 0 }
    #[test, expected_failure(abort_code = 9825, location = fractalmind_collab::delegation)]
    fun a_part_is_settled_once() { let (mut s, _, _, _, whole, p) = failed_part(); settle(&mut s, whole, p); settle(&mut s, whole, p); abort 0 }
    #[test, expected_failure(abort_code = 9825, location = fractalmind_collab::delegation)]
    fun an_open_part_is_not_settled() { let (mut s, _, b, c, whole) = accepted(); let p = part(&mut s, whole, b, c, 10, 900, option::none()); settle(&mut s, whole, p); abort 0 }
}
