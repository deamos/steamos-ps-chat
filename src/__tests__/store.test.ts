import { describe, expect, it } from "vitest";
import { applyPsnEvent, applyStatusUpdateResult, createInitialState } from "../state/psnReducer";

describe("PSN store reducer", () => {
  it("optimisticOnlineStatusRollbackOnDegradedError", () => {
    const start = createInitialState();
    start.onlineStatus = "online";

    const next = applyStatusUpdateResult(start, "online", {
      error: "presence_write_unsupported",
      degraded: true,
    });

    expect(next.onlineStatus).toBe("online");
    expect(next.presenceWriteDegraded).toBe(true);
  });

  it("mergesIncomingChatAndInviteEvents", () => {
    const start = createInitialState();
    start.threads = [
      {
        groupId: "grp-1",
        groupName: "Squad",
        members: ["Alex_PS5"],
        unreadCount: 0,
        hasVoice: false,
      },
    ];

    const afterMsg = applyPsnEvent(start, {
      type: "message",
      groupId: "grp-1",
      summary: "Ready?",
    });
    expect(afterMsg.threads[0].unreadCount).toBe(1);
    expect(afterMsg.threads[0].lastMessage).toBe("Ready?");

    const afterInvite = applyPsnEvent(afterMsg, {
      type: "party_invite",
      payload: {
        invitationId: "inv-7",
        partySessionId: "p-7",
        partyName: "Boss Run",
        fromOnlineId: "Alex_PS5",
      },
    });
    expect(afterInvite.pendingInvites).toHaveLength(1);
    expect(afterInvite.pendingInvites[0].invitationId).toBe("inv-7");
  });
});
