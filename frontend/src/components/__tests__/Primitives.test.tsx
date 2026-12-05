import { useState } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { CircuitStateBadge, ProtocolModeBadge } from "../ui/Badge";
import { SegmentedControl } from "../ui/FormFields";
import { Modal } from "../ui/Modal";
import { SlideOver } from "../ui/SlideOver";

function SegmentedHarness() {
  const [val, setVal] = useState<"1h" | "24h" | "7d">("1h");
  return (
    <SegmentedControl
      ariaLabel="时间窗口"
      value={val}
      onChange={setVal}
      options={[
        { value: "1h", label: "1h" },
        { value: "24h", label: "24h" },
        { value: "7d", label: "7d" },
      ]}
    />
  );
}

describe("UI Primitives & Chinese Gateway Badges", () => {
  it("renders Chinese gateway status badges consistently", () => {
    render(
      <div>
        <CircuitStateBadge state="closed" />
        <CircuitStateBadge state="half_open" />
        <CircuitStateBadge state="open" />
        <ProtocolModeBadge mode="dual" />
        <ProtocolModeBadge mode="chat_completions_only" />
        <ProtocolModeBadge mode="responses_only" />
      </div>,
    );

    expect(screen.getByText("正常")).toBeInTheDocument();
    expect(screen.getByText("半开探测")).toBeInTheDocument();
    expect(screen.getByText("已熔断")).toBeInTheDocument();
    expect(screen.getByText("双协议")).toBeInTheDocument();
    expect(screen.getByText("仅 Chat")).toBeInTheDocument();
    expect(screen.getByText("仅 Responses")).toBeInTheDocument();
  });

  it("updates SegmentedControl active selection cleanly", async () => {
    const user = userEvent.setup();
    render(<SegmentedHarness />);

    const tab1h = screen.getByRole("tab", { name: "1h" });
    const tab24h = screen.getByRole("tab", { name: "24h" });
    expect(tab1h).toHaveAttribute("aria-selected", "true");
    expect(tab24h).toHaveAttribute("aria-selected", "false");

    await user.click(tab24h);
    expect(tab1h).toHaveAttribute("aria-selected", "false");
    expect(tab24h).toHaveAttribute("aria-selected", "true");
  });

  it("mounts and closes Modal and SlideOver cleanly", async () => {
    const user = userEvent.setup();
    function OverlayHarness() {
      const [modalOpen, setModalOpen] = useState(false);
      const [drawerOpen, setDrawerOpen] = useState(false);
      return (
        <div>
          <button type="button" onClick={() => setModalOpen(true)}>
            打开弹窗
          </button>
          <button type="button" onClick={() => setDrawerOpen(true)}>
            打开抽屉
          </button>
          <Modal open={modalOpen} onOpenChange={setModalOpen} title="测试弹窗">
            <div>弹窗正文</div>
          </Modal>
          <SlideOver open={drawerOpen} onOpenChange={setDrawerOpen} title="测试抽屉">
            <div>抽屉正文</div>
          </SlideOver>
        </div>
      );
    }

    render(<OverlayHarness />);

    await user.click(screen.getByRole("button", { name: "打开弹窗" }));
    expect(await screen.findByText("弹窗正文")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "关闭弹窗" }));
    expect(screen.queryByText("弹窗正文")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "打开抽屉" }));
    expect(await screen.findByText("抽屉正文")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "关闭面板" }));
    expect(screen.queryByText("抽屉正文")).not.toBeInTheDocument();
  });
});
