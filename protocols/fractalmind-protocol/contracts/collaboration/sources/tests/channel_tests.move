#[test_only]
module fractalmind_collab::channel_tests {
    use sui::test_scenario::{Self as ts, Scenario};
    use sui::clock::{Self, Clock};
    use std::string::{Self, String};
    use fractalmind_protocol::identity_tests;
    use fractalmind_protocol::identity::{Self, HumanIdentity, DeviceGrant};
    use fractalmind_protocol::organization::Organization;
    use fractalmind_protocol::host::{Self, HostMembership, CoordinatorBinding};
    use fractalmind_collab::channel::{Self, Directory, ChannelBinding, ChannelGrant};

    fun bytes(n: u8): vector<u8> { vector[n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n] }
    fun code(n: u8): vector<u8> { vector[n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n] }
    fun text(value: vector<u8>): String { string::utf8(value) }
    fun chat_actions(): vector<String> { vector[text(b"read"), text(b"ask"), text(b"supplement"), text(b"pause"), text(b"converse")] }
    fun first(): address { identity::signing_address(&bytes(5)) }
    fun second(): address { identity::signing_address(&bytes(6)) }

    fun admit(s: &mut Scenario, key: u8): ID {
        let mut org = ts::take_shared<Organization>(s); let c = ts::take_shared<Clock>(s); let coordinator = ts::take_shared<CoordinatorBinding>(s);
        host::admitted_member_for_testing(&mut org, &coordinator, bytes(key), &c, ts::ctx(s));
        ts::return_shared(coordinator); ts::return_shared(c); ts::return_shared(org);
        ts::next_tx(s, @0xA);
        option::destroy_some(ts::most_recent_id_shared<HostMembership>())
    }
    /// One organization with two Hosts and a Telegram channel on the first.
    fun setup(): (Scenario, ID, ID) {
        let mut s = identity_tests::setup();
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let mut c = ts::take_shared<Clock>(&s);
        clock::set_for_testing(&mut c, 1);
        host::create_coordinator_binding(&mut org, &human, &grant, bytes(9), text(b"https://unit.invalid"), &c, ts::ctx(&mut s));
        ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        channel::init_for_testing(ts::ctx(&mut s));
        ts::next_tx(&mut s, @0xA);
        let a = admit(&mut s, 5); let b = admit(&mut s, 6);
        bind(&mut s, a, b"telegram", 1);
        (s, a, b)
    }
    fun bind(s: &mut Scenario, member_id: ID, kind: vector<u8>, channel_hash: u8) {
        let mut directory = ts::take_shared<Directory>(s); let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s);
        let c = ts::take_shared<Clock>(s); let coordinator = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared_by_id<HostMembership>(s, member_id);
        let id = channel::bind(&mut directory, &org, &human, &grant, &member, &coordinator, text(kind), bytes(channel_hash), bytes(20), &c, ts::ctx(s));
        assert!(channel::channels(&directory, object::id(&org)).contains(&id), 0);
        ts::return_shared(member); ts::return_shared(coordinator); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org); ts::return_shared(directory);
        ts::next_tx(s, @0xA);
    }
    fun rebind(s: &mut Scenario, member_id: ID, version: u64, credential: u8) {
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s);
        let coordinator = ts::take_shared<CoordinatorBinding>(s); let member = ts::take_shared_by_id<HostMembership>(s, member_id); let mut b = ts::take_shared<ChannelBinding>(s);
        channel::rebind(&mut b, &org, &human, &grant, &member, &coordinator, version, bytes(credential), &c, ts::ctx(s));
        assert!(channel::binding_host(&b) == host::membership_host_address(&member) && channel::binding_version(&b) == version + 1, 0);
        ts::return_shared(b); ts::return_shared(member); ts::return_shared(coordinator); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    fun enable(s: &mut Scenario, version: u64, on: bool) {
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s); let mut b = ts::take_shared<ChannelBinding>(s);
        channel::set_enabled(&mut b, &org, &human, &grant, version, on, &c, ts::ctx(s));
        assert!(channel::binding_enabled(&b) == on, 0);
        ts::return_shared(b); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    fun link(s: &mut Scenario, n: u8, account: u8, expires: u64, actions: vector<String>): ID {
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s); let mut b = ts::take_shared<ChannelBinding>(s);
        let id = channel::link_unsigned_for_testing(&mut b, &org, &human, &grant, code(n), bytes(account), expires, actions, &c, ts::ctx(s));
        assert!(channel::links(&b).contains(&id), 0);
        ts::return_shared(b); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
        id
    }
    fun unlink(s: &mut Scenario, link_id: ID) {
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let grant = ts::take_shared<DeviceGrant>(s); let c = ts::take_shared<Clock>(s);
        let mut b = ts::take_shared<ChannelBinding>(s); let mut l = ts::take_shared_by_id<ChannelGrant>(s, link_id);
        channel::unlink(&mut l, &mut b, &org, &human, &grant, 1, &c, ts::ctx(s));
        assert!(channel::grant_revoked(&l) && !channel::links(&b).contains(&link_id), 0);
        ts::return_shared(l); ts::return_shared(b); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }
    /// A Host passing on what an account wrote.
    fun chat(s: &mut Scenario, sender: address, member_id: ID, link_id: ID, account: u8, action: vector<u8>) {
        ts::next_tx(s, sender);
        let org = ts::take_shared<Organization>(s); let human = ts::take_shared<HumanIdentity>(s); let c = ts::take_shared<Clock>(s); let coordinator = ts::take_shared<CoordinatorBinding>(s);
        let member = ts::take_shared_by_id<HostMembership>(s, member_id); let b = ts::take_shared<ChannelBinding>(s); let l = ts::take_shared_by_id<ChannelGrant>(s, link_id);
        channel::assert_chat(&l, &b, &org, &human, &member, &coordinator, bytes(account), text(action), &c, ts::ctx(s));
        ts::return_shared(l); ts::return_shared(b); ts::return_shared(member); ts::return_shared(coordinator); ts::return_shared(c); ts::return_shared(human); ts::return_shared(org);
        ts::next_tx(s, @0xA);
    }

    #[test]
    fun a_linked_account_speaks_through_the_bound_host() {
        let (mut s, a, _) = setup();
        let l = link(&mut s, 1, 30, 1000, chat_actions());
        chat(&mut s, first(), a, l, 30, b"ask"); chat(&mut s, first(), a, l, 30, b"pause");
        // Linking again after unlinking takes a new code.
        unlink(&mut s, l);
        let l = link(&mut s, 2, 30, 1000, vector[text(b"read")]);
        chat(&mut s, first(), a, l, 30, b"read");
        ts::end(s);
    }
    #[test]
    fun a_moved_channel_keeps_its_accounts() {
        let (mut s, _, b) = setup();
        let l = link(&mut s, 1, 30, 1000, chat_actions());
        rebind(&mut s, b, 1, 21);
        chat(&mut s, second(), b, l, 30, b"ask");
        ts::end(s);
    }
    #[test]
    fun a_host_signature_covers_everything_it_says() {
        let org = object::id_from_address(@0x0000000000000000000000000000000000000000000000000000000000000002); let binding = object::id_from_address(@0x0000000000000000000000000000000000000000000000000000000000000028); let member = object::id_from_address(@0x0000000000000000000000000000000000000000000000000000000000000005);
        let (code_hash, tag, key, signature) = (x"c6d7c29883c274038692f18ea4284a295a25464b3ff5bc3db311fe4845fe712b", x"66f0fb85e7c91a3892dcd4fee0378335f1d16e57cea946bd4ac6f93fa2dbd3e7", x"6e7a1cdd29b0b78fd13af4c5598feff4ef2a97166e3ca6f2e4fbfccd80505bf1", x"27d462c834220bb51ab87a44af63b4c5b6e9d7536cbc3b2cbb5ee3c38b72e280f2b1d7806928bf27ab3c90a50ceba3d2655bf5fc935352a2549e94f2c1a1850f");
        // The same vector is in the SDK's and envd's tests.
        assert!(channel::link_code_hash(binding, object::id_from_address(@0x0000000000000000000000000000000000000000000000000000000000000003), x"000102030405060708090a0b0c0d0e0f") == code_hash, 0);
        assert!(channel::proof_holds_for_testing(org, binding, 2, member, 1, code_hash, tag, 1700000300000, signature, key), 1);
        assert!(!channel::proof_holds_for_testing(org, binding, 3, member, 1, code_hash, tag, 1700000300000, signature, key), 2);
        assert!(!channel::proof_holds_for_testing(org, binding, 2, org, 1, code_hash, tag, 1700000300000, signature, key), 3);
        assert!(!channel::proof_holds_for_testing(org, binding, 2, member, 1, code_hash, bytes(1), 1700000300000, signature, key), 4);
        assert!(!channel::proof_holds_for_testing(org, binding, 2, member, 1, code_hash, tag, 1700000300000 + 1, signature, key), 5);
        assert!(!channel::proof_holds_for_testing(org, binding, 2, member, 1, code_hash, tag, 1700000300000, vector[], key), 6);
    }
    #[test, expected_failure(abort_code = 9847, location = fractalmind_collab::channel)]
    fun a_link_without_the_hosts_signature_is_refused() {
        let (s, a, _) = setup(); let mut s = s;
        let org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s);
        let coordinator = ts::take_shared<CoordinatorBinding>(&s); let member = ts::take_shared_by_id<HostMembership>(&s, a); let mut b = ts::take_shared<ChannelBinding>(&s);
        channel::link(&mut b, &org, &human, &grant, &member, &coordinator, code(1), bytes(30), 1000, vector[], chat_actions(), &c, ts::ctx(&mut s));
        abort 0
    }

    // ===== What is refused =====

    #[test, expected_failure(abort_code = 9842, location = fractalmind_collab::channel)]
    fun another_account_is_refused() { let (mut s, a, _) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); chat(&mut s, first(), a, l, 31, b"ask"); ts::end(s); }
    #[test, expected_failure(abort_code = 9846, location = fractalmind_collab::channel)]
    fun an_unlinked_account_is_refused() { let (mut s, a, _) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); unlink(&mut s, l); chat(&mut s, first(), a, l, 30, b"ask"); ts::end(s); }
    #[test, expected_failure(abort_code = 9846, location = fractalmind_collab::channel)]
    fun a_channel_that_is_off_is_refused() { let (mut s, a, _) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); enable(&mut s, 1, false); chat(&mut s, first(), a, l, 30, b"ask"); ts::end(s); }
    #[test, expected_failure(abort_code = 9842, location = fractalmind_collab::channel)]
    fun another_host_is_refused() { let (mut s, _, b) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); chat(&mut s, second(), b, l, 30, b"ask"); ts::end(s); }
    #[test, expected_failure(abort_code = 9842, location = fractalmind_collab::channel)]
    fun another_sender_cannot_use_the_hosts_membership() { let (mut s, a, _) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); chat(&mut s, second(), a, l, 30, b"ask"); ts::end(s); }
    #[test, expected_failure(abort_code = 9842, location = fractalmind_collab::channel)]
    fun the_old_host_is_refused_after_a_move() { let (mut s, a, b) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); rebind(&mut s, b, 1, 21); chat(&mut s, first(), a, l, 30, b"ask"); ts::end(s); }
    #[test, expected_failure]
    fun a_revoked_host_is_refused() {
        let (mut s, a, _) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions());
        let mut org = ts::take_shared<Organization>(&s); let human = ts::take_shared<HumanIdentity>(&s); let grant = ts::take_shared<DeviceGrant>(&s); let c = ts::take_shared<Clock>(&s); let mut member = ts::take_shared_by_id<HostMembership>(&s, a);
        host::revoke_membership(&mut org, &human, &grant, &mut member, &c, ts::ctx(&mut s));
        ts::return_shared(member); ts::return_shared(c); ts::return_shared(grant); ts::return_shared(human); ts::return_shared(org);
        chat(&mut s, first(), a, l, 30, b"ask"); ts::end(s);
    }
    #[test, expected_failure(abort_code = 9842, location = fractalmind_collab::channel)]
    fun an_action_outside_the_link_is_refused() { let (mut s, a, _) = setup(); let l = link(&mut s, 1, 30, 1000, vector[text(b"read")]); chat(&mut s, first(), a, l, 30, b"ask"); ts::end(s); }
    #[test, expected_failure(abort_code = 9841, location = fractalmind_collab::channel)]
    fun a_chat_account_cannot_be_allowed_to_approve() { let (mut s, _, _) = setup(); link(&mut s, 1, 30, 1000, vector[text(b"ask"), text(b"approve")]); ts::end(s); }
    #[test, expected_failure(abort_code = 9841, location = fractalmind_collab::channel)]
    fun a_chat_account_cannot_be_allowed_to_execute() { let (mut s, _, _) = setup(); link(&mut s, 1, 30, 1000, vector[text(b"execute")]); ts::end(s); }
    #[test, expected_failure(abort_code = 9841, location = fractalmind_collab::channel)]
    fun a_chat_account_cannot_be_allowed_to_manage() { let (mut s, _, _) = setup(); link(&mut s, 1, 30, 1000, vector[text(b"manage")]); ts::end(s); }
    #[test, expected_failure(abort_code = 9845, location = fractalmind_collab::channel)]
    fun a_code_works_once() { let (mut s, _, _) = setup(); let l = link(&mut s, 1, 30, 1000, chat_actions()); unlink(&mut s, l); link(&mut s, 1, 30, 1000, chat_actions()); ts::end(s); }
    #[test, expected_failure(abort_code = 9845, location = fractalmind_collab::channel)]
    fun an_account_has_one_link() { let (mut s, _, _) = setup(); link(&mut s, 1, 30, 1000, chat_actions()); link(&mut s, 2, 30, 1000, chat_actions()); ts::end(s); }
    #[test, expected_failure(abort_code = 9844, location = fractalmind_collab::channel)]
    fun a_code_does_not_last() { let (mut s, _, _) = setup(); link(&mut s, 1, 30, 600002, chat_actions()); ts::end(s); }
    #[test, expected_failure(abort_code = 9844, location = fractalmind_collab::channel)]
    fun an_expired_code_is_refused() { let (mut s, _, _) = setup(); link(&mut s, 1, 30, 1, chat_actions()); ts::end(s); }
    #[test, expected_failure(abort_code = 9845, location = fractalmind_collab::channel)]
    fun a_channel_has_one_binding() { let (mut s, _, b) = setup(); bind(&mut s, b, b"telegram", 1); ts::end(s); }
    #[test, expected_failure(abort_code = 9841, location = fractalmind_collab::channel)]
    fun an_unknown_kind_is_refused() { let (mut s, _, b) = setup(); bind(&mut s, b, b"fax", 2); ts::end(s); }
    #[test, expected_failure(abort_code = 9843, location = fractalmind_collab::channel)]
    fun a_stale_change_is_refused() { let (mut s, _, _) = setup(); enable(&mut s, 1, false); enable(&mut s, 1, true); ts::end(s); }
    #[test, expected_failure(abort_code = 9841, location = fractalmind_collab::channel)]
    fun a_move_needs_new_credentials() { let (mut s, _, b) = setup(); rebind(&mut s, b, 1, 20); ts::end(s); }
}
