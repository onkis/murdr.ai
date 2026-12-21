import XCTest
@testable import Murdr

final class TranscriptTests: XCTestCase {
    private func row(
        _ id: String, kind: String, parent: String? = nil, status: String? = nil,
        content: String = "", at seconds: TimeInterval
    ) -> AgentMessage {
        AgentMessage(
            id: id, threadId: "t", role: kind == "user_prompt" ? "user" : "assistant",
            content: content, status: status, kind: AgentMessage.Kind(rawValue: kind),
            parentUserMessageId: parent, payload: nil, errorDetail: nil,
            createdAt: Date(timeIntervalSince1970: seconds), completedAt: nil
        )
    }

    func testGroupsRowsUnderTheirPrompt() {
        var transcript = Transcript()
        transcript.merge([
            row("p1", kind: "user_prompt", status: "completed", at: 1),
            row("a1", kind: "assistant_text", parent: "p1", at: 2),
            row("p2", kind: "user_prompt", status: "running", at: 3),
            row("t1", kind: "tool_use", parent: "p2", at: 4),
        ])

        XCTAssertEqual(transcript.turns.map(\.id), ["p1", "p2"])
        XCTAssertEqual(transcript.turns[0].prompt?.id, "p1")
        XCTAssertEqual(transcript.turns[0].children.map(\.id), ["a1"])
        XCTAssertFalse(transcript.turns[0].isRunning)
        XCTAssertTrue(transcript.turns[1].isRunning)
        XCTAssertTrue(transcript.hasRunningTurn)
        XCTAssertEqual(transcript.turns[1].visibleRows.count, 0)
        XCTAssertEqual(transcript.turns[1].activityRows.map(\.id), ["t1"])
    }

    /// After the app comes back from the background, the stream replays the
    /// answer but not the prompt's status change; the re-read of recent turns
    /// brings the completed prompt row, and that alone must end the turn.
    func testRefreshedPromptStatusEndsATurnWhoseAnswerAlreadyArrived() {
        var transcript = Transcript()
        transcript.merge([
            row("p1", kind: "user_prompt", status: "running", at: 1),
            row("t1", kind: "tool_use", parent: "p1", at: 2),
            row("a1", kind: "assistant_text", parent: "p1", content: "Here it is", at: 3),
        ])
        XCTAssertTrue(transcript.hasRunningTurn, "the answer row alone does not end the turn")

        transcript.merge([row("p1", kind: "user_prompt", status: "completed", at: 1)])

        XCTAssertFalse(transcript.hasRunningTurn)
        XCTAssertEqual(transcript.turns.first?.children.map(\.id), ["t1", "a1"])
    }

    func testMergeIsIdempotentAndReplacesById() {
        var transcript = Transcript()
        let prompt = row("p1", kind: "user_prompt", status: "running", at: 1)
        let reply = row("a1", kind: "assistant_text", parent: "p1", content: "partial", at: 2)
        transcript.merge([prompt, reply])
        transcript.merge([prompt, reply])
        XCTAssertEqual(transcript.turns.count, 1)
        XCTAssertEqual(transcript.turns[0].children.count, 1)

        // The same rows again, updated: the prompt finished, the text grew.
        transcript.merge([
            row("p1", kind: "user_prompt", status: "completed", at: 1),
            row("a1", kind: "assistant_text", parent: "p1", content: "whole", at: 2),
        ])
        XCTAssertEqual(transcript.turns.count, 1)
        XCTAssertEqual(transcript.turns[0].children.map(\.content), ["whole"])
        XCTAssertFalse(transcript.hasRunningTurn)
    }

    func testPromptRowIsNeverAlsoAChild() {
        var transcript = Transcript()
        transcript.merge([row("p1", kind: "user_prompt", status: "running", at: 1)])
        transcript.merge([row("p1", kind: "user_prompt", status: "completed", at: 1)])
        XCTAssertEqual(transcript.turns[0].children.count, 0)
    }

    func testChildArrivingBeforeItsPrompt() {
        var transcript = Transcript()
        transcript.merge([row("a1", kind: "assistant_text", parent: "p1", at: 2)])
        XCTAssertNil(transcript.turns[0].prompt)
        transcript.merge([row("p1", kind: "user_prompt", status: "completed", at: 1)])
        XCTAssertEqual(transcript.turns.count, 1)
        XCTAssertEqual(transcript.turns[0].prompt?.id, "p1")
        XCTAssertEqual(transcript.turns[0].children.map(\.id), ["a1"])
    }

    func testOlderPageIsPlacedBeforeNewerTurns() {
        var transcript = Transcript()
        transcript.merge([
            row("p3", kind: "user_prompt", status: "completed", at: 30),
            row("a3", kind: "assistant_text", parent: "p3", at: 31),
        ])
        transcript.merge([
            row("p1", kind: "user_prompt", status: "completed", at: 10),
            row("a1b", kind: "assistant_text", parent: "p1", at: 12),
            row("a1a", kind: "assistant_text", parent: "p1", at: 11),
            row("p2", kind: "user_prompt", status: "completed", at: 20),
        ])
        XCTAssertEqual(transcript.turns.map(\.id), ["p1", "p2", "p3"])
        XCTAssertEqual(transcript.turns[0].children.map(\.id), ["a1a", "a1b"])
    }

    func testResumeDateIsJustBeforeTheNewestRow() throws {
        var transcript = Transcript()
        XCTAssertNil(transcript.resumeDate)
        transcript.merge([
            row("p1", kind: "user_prompt", status: "completed", at: 100),
            row("a1", kind: "assistant_text", parent: "p1", at: 105),
        ])
        let resume = try XCTUnwrap(transcript.resumeDate)
        XCTAssertLessThan(resume, Date(timeIntervalSince1970: 105))
        XCTAssertGreaterThan(resume, Date(timeIntervalSince1970: 104.9))
    }

    // MARK: Live text

    func testDeltasInOrderAppend() {
        var live = LiveText()
        live = live.applying(StreamDelta(parentUserMessageId: "p", seq: 1, text: "Hel"))
        live = live.applying(StreamDelta(parentUserMessageId: "p", seq: 2, text: "lo"))
        XCTAssertEqual(live, LiveText(text: "Hello", seq: 2))
    }

    func testJoiningMidAnswerStartsWithEllipsis() {
        let live = LiveText().applying(StreamDelta(parentUserMessageId: "p", seq: 7, text: "lo"))
        XCTAssertEqual(live.text, "…lo")
        XCTAssertEqual(live.seq, 7)
    }

    func testSettlingKeepsTheSequenceSoTheNextBlockIsNotAMidAnswerJoin() {
        var live = LiveText()
        live = live.applying(StreamDelta(parentUserMessageId: "p", seq: 1, text: "First."))
        live = live.settled()
        XCTAssertEqual(live.text, "")
        live = live.applying(StreamDelta(parentUserMessageId: "p", seq: 2, text: "Second."))
        XCTAssertEqual(live.text, "Second.")
    }
}
