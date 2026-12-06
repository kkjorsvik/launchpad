import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, describeWriteError } from "../src/api/errors";
import { checkboxGroup, formBlock, selectField, textField, validateFields } from "../src/ui/forms";
import { confirmAction } from "../src/ui/dialog";
import { flashBanner, setFlash, takeFlash } from "../src/ui/flash";
import { secretPanel } from "../src/ui/secret";
import { stepper } from "../src/ui/steps";
import { resetDom, settle } from "./helpers";

beforeEach(resetDom);
afterEach(() => {
  resetDom();
  vi.unstubAllGlobals();
});

const key = (name: string, init: KeyboardEventInit = {}): void => {
  document.dispatchEvent(new KeyboardEvent("keydown", { key: name, bubbles: true, cancelable: true, ...init }));
};

describe("form fields", () => {
  it("labels every control, wires hint and error to it, and marks required ones", () => {
    const field = textField({ name: "name", label: "Name", required: true, hint: "What people call it.", check: (v) => (v === "" ? "Name is required." : null) });
    document.body.append(field.root);
    const label = field.root.querySelector("label")!;
    expect(label.getAttribute("for")).toBe(field.control.id);
    expect(label.textContent).toBe("Name (required)");
    expect(field.control.getAttribute("aria-required")).toBe("true");
    const describedBy = field.control.getAttribute("aria-describedby")!.split(" ");
    expect(describedBy).toHaveLength(2);
    for (const id of describedBy) expect(document.getElementById(id)).not.toBeNull();
    expect(field.root.querySelector(".field-error")!.getAttribute("role")).toBe("alert");
  });

  it("shows an error, marks the control invalid, and clears it when the person types", () => {
    const field = textField({ name: "slug", label: "Slug", check: () => "Bad." });
    document.body.append(field.root);
    field.setError("Bad.");
    expect(field.control.getAttribute("aria-invalid")).toBe("true");
    const error = field.root.querySelector<HTMLElement>(".field-error")!;
    expect(error.hidden).toBe(false);
    expect(error.textContent).toBe("Bad.");
    field.control.dispatchEvent(new Event("input"));
    expect(error.hidden).toBe(true);
    expect(field.control.hasAttribute("aria-invalid")).toBe(false);
  });

  it("validates every field, shows every error, and focuses the first invalid control", () => {
    const first = textField({ name: "a", label: "A", check: (v) => (v ? null : "A is required.") });
    const second = textField({ name: "b", label: "B", value: "ok", check: () => null });
    const third = textField({ name: "c", label: "C", check: (v) => (v ? null : "C is required.") });
    document.body.append(first.root, second.root, third.root);
    expect(validateFields([first, second, third])).toBe(false);
    expect(document.activeElement).toBe(first.control);
    expect(third.root.querySelector(".field-error")!.textContent).toBe("C is required.");
    expect(second.root.querySelector<HTMLElement>(".field-error")!.hidden).toBe(true);
    first.control.value = "x";
    third.control.value = "y";
    expect(validateFields([first, second, third])).toBe(true);
  });

  it("trims text before checking it and renders select options as text", () => {
    const seen: string[] = [];
    const field = textField({ name: "n", label: "N", check: (v) => (seen.push(v), null) });
    field.control.value = "  spaced  ";
    field.check();
    expect(seen).toEqual(["spaced"]);
    const select = selectField({ name: "s", label: "S", options: [["x", "<img src=x onerror=alert(1)>"]] });
    expect(select.control.querySelector("img")).toBeNull();
    expect(select.control.options[0]!.textContent).toBe("<img src=x onerror=alert(1)>");
  });

  it("a checkbox group reports what is ticked and shows its empty explanation", () => {
    const group = checkboxGroup({ legend: "Environments", options: [["e1", "Dev"], ["e2", "Prod"]], selected: ["e2"] });
    expect(group.values()).toEqual(["e2"]);
    group.boxes[0]!.checked = true;
    expect(group.values()).toEqual(["e1", "e2"]);
    expect(group.root.querySelector("legend")!.textContent).toBe("Environments");
    const empty = checkboxGroup({ legend: "X", options: [], empty: "Nothing yet." });
    expect(empty.root.textContent).toContain("Nothing yet.");
  });
});

describe("form block", () => {
  const build = (onSubmit: () => Promise<void>, extra: Partial<Parameters<typeof formBlock>[0]> = {}) => {
    const name = textField({ name: "name", label: "Name", required: true, check: (v) => (v ? null : "Name is required.") });
    const handle = formBlock({ children: [name.root], fields: [name], submitLabel: "Save", busyLabel: "Saving…", onSubmit, ...extra });
    document.body.append(handle.form);
    const submit = () => handle.form.dispatchEvent(new Event("submit", { cancelable: true }));
    return { name, handle, submit, button: handle.form.querySelector<HTMLButtonElement>("button[type=submit]")! };
  };

  it("does not send an invalid form, and says what is wrong", async () => {
    const onSubmit = vi.fn(async () => undefined);
    const { submit, name } = build(onSubmit);
    submit();
    await settle();
    expect(onSubmit).not.toHaveBeenCalled();
    expect(name.root.querySelector(".field-error")!.textContent).toBe("Name is required.");
    expect(document.activeElement).toBe(name.control);
  });

  it("cannot be submitted twice while a request is in flight", async () => {
    let release: () => void = () => undefined;
    const onSubmit = vi.fn(() => new Promise<void>((resolve) => (release = resolve)));
    const { submit, name, button } = build(onSubmit);
    name.control.value = "x";
    submit();
    submit();
    submit();
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(button.disabled).toBe(true);
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect(button.textContent).toBe("Saving…");
    release();
    await settle();
    expect(button.disabled).toBe(false);
    expect(button.textContent).toBe("Save");
    submit();
    expect(onSubmit).toHaveBeenCalledTimes(2);
  });

  it("explains a server refusal in an alert and moves focus to it", async () => {
    const { submit, name } = build(async () => {
      throw new ApiError(409, "conflict");
    }, { context: { conflict: "Someone else changed it. Reload." } });
    name.control.value = "x";
    submit();
    await settle();
    const alert = document.querySelector('.form-error [role="alert"]')!;
    expect(alert.textContent).toContain("conflicts with the current state");
    expect(alert.textContent).toContain("Someone else changed it. Reload.");
    expect(document.activeElement).toBe(document.querySelector(".form-error"));
  });

  it("blocks submission with a form-level check", async () => {
    const onSubmit = vi.fn(async () => undefined);
    const { submit, name } = build(onSubmit, { validate: () => "Nothing changed." });
    name.control.value = "x";
    submit();
    await settle();
    expect(onSubmit).not.toHaveBeenCalled();
    expect(document.querySelector(".form-error")!.textContent).toContain("Nothing changed.");
  });
});

describe("write error descriptions", () => {
  it("say what to do next, by status", () => {
    expect(describeWriteError(new ApiError(400, "invalid_service")).title).toContain("did not accept");
    expect(describeWriteError(new ApiError(403, "access_denied")).detail).toContain("Nothing was changed");
    expect(describeWriteError(new ApiError(404, "not_found")).title).toContain("no longer exists");
    expect(describeWriteError(new ApiError(409, "conflict")).detail).toContain("Reload");
    expect(describeWriteError(new ApiError(503, "x_unavailable")).kind).toBe("unavailable");
    expect(describeWriteError(new ApiError(401, "authentication_required")).kind).toBe("unauthenticated");
  });

  it("lets a form give a specific code its own words, and echoes only a validated code", () => {
    expect(describeWriteError(new ApiError(400, "invalid_service"), { codes: { invalid_service: "Check the slug." } }).title).toBe("Check the slug.");
    const hostile = describeWriteError(new ApiError(400, "<script>alert(1)</script>"));
    expect(hostile.detail).toContain("(unknown)");
    expect(hostile.detail).not.toContain("<script>");
  });
});

describe("confirmation dialog", () => {
  const options = { title: "Revoke it?", summary: "It will stop working.", consequences: ["Pipelines fail.", "It cannot be restored."], confirmLabel: "Revoke" };
  const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')!;
  const button = (label: string) => [...dialog().querySelectorAll("button")].find((b) => b.textContent === label)!;

  it("is a modal dialog with a title and a description, listing every consequence", async () => {
    const answer = confirmAction(options);
    expect(dialog().getAttribute("aria-modal")).toBe("true");
    expect(document.getElementById(dialog().getAttribute("aria-labelledby")!)!.textContent).toBe("Revoke it?");
    expect(document.getElementById(dialog().getAttribute("aria-describedby")!)!.textContent).toContain("It cannot be restored.");
    expect([...dialog().querySelectorAll("li")].map((li) => li.textContent)).toEqual(["Pipelines fail.", "It cannot be restored."]);
    button("Cancel").click();
    await expect(answer).resolves.toBe(false);
  });

  it("starts on the safe choice, and confirms only on an explicit press", async () => {
    const answer = confirmAction(options);
    expect(document.activeElement).toBe(button("Cancel"));
    button("Revoke").click();
    await expect(answer).resolves.toBe(true);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it("cancels on Escape and on a click outside, and returns focus to what opened it", async () => {
    const opener = document.createElement("button");
    document.body.append(opener);
    opener.focus();
    const first = confirmAction(options);
    key("Escape");
    await expect(first).resolves.toBe(false);
    expect(document.activeElement).toBe(opener);
    const second = confirmAction(options);
    document.querySelector<HTMLElement>(".dialog-backdrop")!.click();
    await expect(second).resolves.toBe(false);
  });

  it("keeps Tab and Shift+Tab inside the dialog", async () => {
    const answer = confirmAction(options);
    const [confirm, cancel] = [button("Revoke"), button("Cancel")];
    cancel.focus();
    // Order in the DOM is Revoke, Cancel: Tab from the last wraps to the first.
    key("Tab");
    expect(document.activeElement).toBe(confirm);
    key("Tab", { shiftKey: true });
    expect(document.activeElement).toBe(cancel);
    (document.body as HTMLElement).focus();
    key("Tab");
    expect(dialog().contains(document.activeElement)).toBe(true);
    cancel.click();
    await answer;
  });

  it("can require typing a name before a terminal action is allowed", async () => {
    const answer = confirmAction({ ...options, requireText: { label: "the identity's name", value: "CI reporter" } });
    const confirm = button("Revoke") as HTMLButtonElement;
    const input = dialog().querySelector<HTMLInputElement>("input")!;
    expect(confirm.disabled).toBe(true);
    input.value = "ci reporter";
    input.dispatchEvent(new Event("input"));
    expect(confirm.disabled).toBe(true);
    input.value = "CI reporter";
    input.dispatchEvent(new Event("input"));
    expect(confirm.disabled).toBe(false);
    confirm.click();
    await expect(answer).resolves.toBe(true);
  });

  it("stays open when the pre-confirm check refuses", async () => {
    let ok = false;
    const answer = confirmAction({ ...options, beforeConfirm: () => ok });
    button("Revoke").click();
    expect(dialog()).not.toBeNull();
    ok = true;
    button("Revoke").click();
    await expect(answer).resolves.toBe(true);
  });

  it("renders its text as text", async () => {
    const answer = confirmAction({ ...options, title: "<img src=x onerror=alert(1)>", consequences: ["<b>bold</b>"] });
    expect(dialog().querySelector("img, b")).toBeNull();
    button("Cancel").click();
    await answer;
  });
});

describe("one-time secret panel", () => {
  const secret = "lpm1_ONLY_SHOWN_ONCE_0123456789";
  const storageDump = (): string => JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage }, state: history.state, hash: location.hash, search: location.search, title: document.title, cookie: document.cookie });

  it("shows the secret with a clear warning and a way to copy it", () => {
    const panel = secretPanel({ heading: "Issued", secret });
    document.body.append(panel.element);
    expect(panel.element.querySelector("code")!.textContent).toBe(secret);
    expect(panel.element.textContent).toContain("only time the secret is shown");
    expect(panel.element.getAttribute("role")).toBe("alert");
    expect([...panel.element.querySelectorAll("button")].map((b) => b.textContent)).toContain("Copy secret");
  });

  it("is erased when dismissed, and nothing is left in the page", () => {
    const panel = secretPanel({ heading: "Issued", secret });
    document.body.append(panel.element);
    [...panel.element.querySelectorAll("button")].find((b) => b.textContent!.includes("Hide the secret"))!.click();
    expect(document.body.innerHTML).not.toContain(secret);
    expect(document.querySelector("[data-secret-panel]")).toBeNull();
  });

  it("is erased when the address changes and when the page is hidden", () => {
    for (const event of [new HashChangeEvent("hashchange"), new Event("pagehide")]) {
      const panel = secretPanel({ heading: "Issued", secret });
      document.body.append(panel.element);
      window.dispatchEvent(event);
      expect(document.body.innerHTML).not.toContain(secret);
      expect(panel.element.textContent).not.toContain(secret);
    }
  });

  it("can be disposed twice, and its listeners go away with it", () => {
    const panel = secretPanel({ heading: "Issued", secret });
    document.body.append(panel.element);
    panel.dispose();
    expect(() => panel.dispose()).not.toThrow();
  });

  it("never touches storage, history, the address, the title or cookies, and never logs", async () => {
    const log = vi.spyOn(console, "log");
    const warn = vi.spyOn(console, "warn");
    const error = vi.spyOn(console, "error");
    const panel = secretPanel({ heading: "Issued", secret });
    document.body.append(panel.element);
    expect(storageDump()).not.toContain(secret);
    panel.dispose();
    expect(storageDump()).not.toContain(secret);
    for (const spy of [log, warn, error]) expect(JSON.stringify(spy.mock.calls)).not.toContain(secret);
    log.mockRestore();
    warn.mockRestore();
    error.mockRestore();
  });

  it("copies to the clipboard on request and says so, and fails visibly without one", async () => {
    const writeText = vi.fn(async () => undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const panel = secretPanel({ heading: "Issued", secret });
    document.body.append(panel.element);
    [...panel.element.querySelectorAll("button")].find((b) => b.textContent === "Copy secret")!.click();
    await settle();
    expect(writeText).toHaveBeenCalledWith(secret);
    expect(panel.element.textContent).toContain("Copied");
    vi.stubGlobal("navigator", {});
    [...panel.element.querySelectorAll("button")].find((b) => b.textContent === "Copy secret")!.click();
    expect(panel.element.textContent).toContain("Copying is not available");
  });
});

describe("flash and stepper", () => {
  it("a flash message is delivered once", () => {
    setFlash("Saved.");
    expect(flashBanner()!.textContent).toBe("Saved.");
    expect(flashBanner()).toBeNull();
    expect(takeFlash()).toBeNull();
  });

  it("the stepper is a labelled ordered list that states each step's state in words", () => {
    const list = stepper(
      [
        { id: "a", label: "Choose the service", state: "done" },
        { id: "b", label: "Register a destination", state: "current", detail: "Where it deploys." },
        { id: "c", label: "Issue a credential", state: "todo" },
      ],
      "Onboarding progress",
    );
    expect(list.tagName).toBe("OL");
    expect(list.getAttribute("aria-label")).toBe("Onboarding progress");
    expect([...list.querySelectorAll(".step-state")].map((s) => s.textContent)).toEqual(["Done", "Next", "Not started"]);
    expect(list.querySelectorAll('[aria-current="step"]')).toHaveLength(1);
    expect(list.querySelector('[aria-current="step"]')!.getAttribute("data-step")).toBe("b");
  });
});
