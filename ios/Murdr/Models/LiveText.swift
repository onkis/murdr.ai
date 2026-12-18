import Foundation

/// One streamed piece of assistant text: the stream's `event: delta` frame.
///
/// Deltas are numbered from 1 within a run. They carry no event id, so the
/// server never replays one; the stored `assistant_text` row that follows
/// carries the whole text.
struct StreamDelta: Codable, Equatable, Sendable {
    var parentUserMessageId: String
    var seq: Int
    var text: String

    enum CodingKeys: String, CodingKey {
        case seq, text
        case parentUserMessageId = "parent_user_message_id"
    }

    init(parentUserMessageId: String, seq: Int, text: String) {
        self.parentUserMessageId = parentUserMessageId
        self.seq = seq
        self.text = text
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        parentUserMessageId = try container.decode(String.self, forKey: .parentUserMessageId)
        seq = try container.decodeIfPresent(Int.self, forKey: .seq) ?? 0
        text = try container.decodeIfPresent(String.self, forKey: .text) ?? ""
    }
}

/// The text being typed out for one turn, built from deltas.
///
/// The same rules as `applyLiveDelta` and `_settleLiveText` in
/// `frontend/agent/pages/AgentPage.vue`, so both clients show the same thing.
struct LiveText: Equatable, Sendable {
    var text = ""
    var seq = 0

    /// Appends a delta. A gap in the numbering with no text yet means this
    /// client joined mid-answer, so the text opens with an ellipsis instead of
    /// pretending to be the beginning.
    func applying(_ delta: StreamDelta) -> LiveText {
        var text = text
        if text.isEmpty, delta.seq != seq + 1 { text = "…" }
        return LiveText(text: text + delta.text, seq: delta.seq)
    }

    /// The stored row carrying this text has arrived, so the live copy goes.
    /// The sequence number stays, so the run's next block of text is not
    /// mistaken for a mid-answer join.
    func settled() -> LiveText {
        LiveText(text: "", seq: seq)
    }
}
