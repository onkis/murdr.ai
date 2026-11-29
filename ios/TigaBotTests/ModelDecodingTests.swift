import XCTest
@testable import TigaBot

/// JSON in the shapes the Go handlers emit (`pkg/model`, `pkg/handlers`).
final class ModelDecodingTests: XCTestCase {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try APIClient.decoder.decode(type, from: Data(json.utf8))
    }

    func testCurrentUser() throws {
        let user = try decode(CurrentUser.self, #"""
        {"id":"7c0e","name":"Ada Lovelace","email":"ada@example.com","is_email_verified":true,
         "timezone":"Europe/London","CreatedAt":"2026-11-24T10:00:00Z","UpdatedAt":"2026-11-24T10:00:00Z",
         "is_admin":false,"permissions":{"is_agent_admin":true}}
        """#)
        XCTAssertEqual(user.name, "Ada Lovelace")
        XCTAssertEqual(user.initials, "AL")
        XCTAssertTrue(user.isAgentAdmin)
        XCTAssertEqual(user.isAdmin, false)
    }

    func testOrg() throws {
        let org = try decode(Org.self, #"""
        {"id":"o1","name":"Analytical Engines","max_credit_budget":0,"llm_proxy_disabled":false,
         "created_at":"2026-11-24T10:00:00Z","updated_at":"2026-11-24T10:00:00Z"}
        """#)
        XCTAssertEqual(org.name, "Analytical Engines")
    }

    func testAgentList() throws {
        let agents = try decode([Agent].self, #"""
        [{"id":"a1","org_id":"o1","user_id":"7c0e","name":"Clarence","status":2,
          "settings":{"model":"anthropic/claude-sonnet-5-5","api_key":"","base_url":"","max_iters":50,
                      "work_dir":"/root","memory_mb":2048,"skills":[]},
          "agent_credit_limits":{"session_limit":0,"daily_limit":0,"daily_limit_enabled":false,
                                 "weekly_limit":0,"weekly_limit_enabled":false,"absolute_limit":0,
                                 "absolute_limit_enabled":false,"is_credit_limit_locked_by_admin":false},
          "has_api_key":false,"role_name":"","role_description":"","working_group":null,
          "setup_stage":"","setup_error":"","created_at":"2026-11-24T10:00:00.123456789Z",
          "updated_at":"2026-11-25T10:00:00Z","deleted_at":null,
          "owner_name":"Ada Lovelace","credits_used_today":1200},
         {"id":"a2","org_id":"o1","user_id":"7c0e","name":"Dormant","status":6,
          "settings":{"model":"openrouter/x-ai/grok"},
          "agent_credit_limits":{"daily_limit":5000,"daily_limit_enabled":true},
          "created_at":"2026-11-24T10:00:00Z","updated_at":"2026-11-25T10:00:00Z",
          "owner_name":"Ada Lovelace","credits_used_today":0},
         {"id":"a3","name":"Future","status":42}]
        """#)

        XCTAssertEqual(agents[0].state, .running)
        XCTAssertNil(agents[0].unavailableReason)
        XCTAssertEqual(agents[0].settings?.model, "anthropic/claude-sonnet-5-5")
        XCTAssertEqual(agents[0].ownerName, "Ada Lovelace")
        // An unset daily limit falls back to the server's default ceiling.
        XCTAssertEqual(agents[0].dailyUsage, AgentDailyUsage(used: 1200, limit: 35_000))
        XCTAssertNotNil(agents[0].createdAt)

        XCTAssertEqual(agents[1].state, .deactivated)
        XCTAssertNotNil(agents[1].unavailableReason)
        XCTAssertEqual(agents[1].dailyUsage?.limit, 5000)

        // A status this build has never heard of must not break the list.
        XCTAssertNil(agents[2].state)
        XCTAssertEqual(agents[2].statusLabel, "Unknown")
        XCTAssertNil(agents[2].dailyUsage)
    }

    func testThreadList() throws {
        let threads = try decode([AgentThread].self, #"""
        [{"id":"t1","agent_config_id":"a1","title":"Weekly report","created_at":"2026-11-24T10:00:00Z",
          "updated_at":"2026-11-24T11:00:00.5Z"},
         {"id":"t2","agent_config_id":"a1","title":"","created_at":"2026-11-24T10:00:00Z",
          "updated_at":"2026-11-24T10:00:00Z"}]
        """#)
        XCTAssertEqual(threads[0].displayTitle, "Weekly report")
        XCTAssertEqual(threads[1].displayTitle, "New thread")
    }

    func testHistoryPageWithEveryKind() throws {
        let page = try decode(MessageHistoryPage.self, #"""
        {"has_more":true,"messages":[
          {"id":"p1","org_id":"o1","user_id":"u","agent_config_id":"a1","agent_convo_thread_id":"t1",
           "role":"user","kind":"user_prompt","content":"Summarise this","status":"running",
           "error_detail":"","parent_user_message_id":null,"agent_scheduled_task_run_id":null,
           "payload":null,"source_metadata":null,"runner_proc_name":"",
           "created_at":"2026-11-24T10:00:00.000001Z","updated_at":"2026-11-24T10:00:00Z","completed_at":null},
          {"id":"f1","agent_convo_thread_id":"t1","role":"user","kind":"file_upload","content":"report.pdf",
           "status":"completed","parent_user_message_id":"p1",
           "payload":{"file_name":"report.pdf","file_size":1048576,"path":"/root/uploads/report.pdf","is_missing":false},
           "created_at":"2026-11-24T10:00:01Z"},
          {"id":"s1","agent_convo_thread_id":"t1","role":"assistant","kind":"step_start","content":"",
           "parent_user_message_id":"p1","payload":{},"created_at":"2026-11-24T10:00:02Z"},
          {"id":"u1","agent_convo_thread_id":"t1","role":"assistant","kind":"tool_use","content":"",
           "parent_user_message_id":"p1","payload":{"tool":"read","status":"completed"},
           "created_at":"2026-11-24T10:00:03Z"},
          {"id":"u2","agent_convo_thread_id":"t1","role":"assistant","kind":"tool_use","content":"",
           "parent_user_message_id":"p1","payload":"{\"tool\":\"bash\",\"status\":\"completed\"}",
           "created_at":"2026-11-24T10:00:04Z"},
          {"id":"a1","agent_convo_thread_id":"t1","role":"assistant","kind":"assistant_text",
           "content":"Here is the summary.","parent_user_message_id":"p1","created_at":"2026-11-24T10:00:05Z"},
          {"id":"r1","agent_convo_thread_id":"t1","role":"assistant","kind":"result","content":"",
           "parent_user_message_id":"p1","payload":{"finish_reason":"stop","cost":0.01,"tokens":{"input":10}},
           "created_at":"2026-11-24T10:00:06Z"},
          {"id":"e1","agent_convo_thread_id":"t1","role":"error","kind":"error","content":"boom",
           "error_detail":"Credit limit reached","parent_user_message_id":"p1","created_at":"2026-11-24T10:00:07Z"},
          {"id":"o1","agent_convo_thread_id":"t1","role":"assistant","kind":"scheduled_task_outcome",
           "content":"Task finished","parent_user_message_id":"p1","payload":{"status":"completed"},
           "created_at":"2026-11-24T10:00:08Z"},
          {"id":"n1","agent_convo_thread_id":"t1","role":"assistant","kind":"brand_new_kind","content":"?",
           "parent_user_message_id":"p1","payload":[1,2,3],"created_at":"2026-11-24T10:00:09Z"},
          {"id":"l1","agent_convo_thread_id":"t1","role":"assistant","kind":"","content":"Legacy prose",
           "parent_user_message_id":"p1","created_at":"2026-11-24T10:00:10Z"}
        ]}
        """#)

        XCTAssertTrue(page.hasMore)
        let byId = Dictionary(uniqueKeysWithValues: page.messages.map { ($0.id, $0) })

        XCTAssertEqual(byId["p1"]?.resolvedKind, .userPrompt)
        XCTAssertEqual(byId["p1"]?.isInProgress, true)
        XCTAssertEqual(byId["p1"]?.threadId, "t1")
        XCTAssertNil(byId["p1"]?.parentUserMessageId)

        XCTAssertEqual(byId["f1"]?.resolvedKind, .fileUpload)
        XCTAssertEqual(byId["f1"]?.payload?.fileName, "report.pdf")
        XCTAssertEqual(byId["f1"]?.payload?.fileSize, 1_048_576)
        XCTAssertTrue(byId["f1"]?.fileLabel.hasPrefix("report.pdf · ") ?? false)

        XCTAssertEqual(byId["u1"]?.payload?.tool, "read")
        XCTAssertEqual(byId["u1"]?.activityLabel, "Read context")
        XCTAssertEqual(byId["u1"]?.runningActivityLabel, "Reading context…")
        // A payload that arrives as a JSON string is read the same way.
        XCTAssertEqual(byId["u2"]?.payload?.tool, "bash")
        XCTAssertEqual(byId["u2"]?.activityLabel, "Ran an operation")

        XCTAssertEqual(byId["s1"]?.isInternalActivity, true)
        XCTAssertEqual(byId["r1"]?.isInternalActivity, true)
        XCTAssertEqual(byId["a1"]?.isInternalActivity, false)
        XCTAssertEqual(byId["e1"]?.errorDetail, "Credit limit reached")
        XCTAssertEqual(byId["o1"]?.resolvedKind, .scheduledTaskOutcome)

        // Unknown kinds and odd payloads decode rather than failing the page.
        XCTAssertEqual(byId["n1"]?.resolvedKind, .unknown("brand_new_kind"))
        XCTAssertNil(byId["n1"]?.payload?.tool)
        XCTAssertEqual(byId["l1"]?.resolvedKind, .assistantText)
    }

    func testDatesWithAndWithoutFractionalSeconds() throws {
        struct Stamp: Decodable { let at: Date }
        let whole = try decode(Stamp.self, #"{"at":"2026-11-24T10:00:00Z"}"#)
        let nanos = try decode(Stamp.self, #"{"at":"2026-11-24T10:00:00.123456789Z"}"#)
        let offset = try decode(Stamp.self, #"{"at":"2026-11-24T11:00:00+01:00"}"#)
        XCTAssertEqual(whole.at, offset.at)
        XCTAssertEqual(nanos.at.timeIntervalSince(whole.at), 0.123, accuracy: 0.001)
    }
}
