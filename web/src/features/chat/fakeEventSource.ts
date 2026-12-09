// A small stand-in for the browser's EventSource, for tests: it records the
// URLs opened and lets a test send events.

import { assert } from "vitest";

type Listener = (event: MessageEvent<string>) => void;

export class FakeEventSource {
  static opened: FakeEventSource[] = [];

  readonly url: string;
  isClosed = false;
  private readonly listeners: { type: string; listener: Listener }[] = [];

  constructor(url: string) {
    this.url = url;
    FakeEventSource.opened.push(this);
  }

  addEventListener(type: string, listener: Listener): void {
    this.listeners.push({ type, listener });
  }

  close(): void {
    this.isClosed = true;
  }

  /** Sends an event of type with data to the listeners. */
  emit(type: string, data = ""): void {
    for (const entry of this.listeners)
      if (entry.type === type) entry.listener(new MessageEvent(type, { data }));
  }

  /** The source opened last; fails the test if none was opened. */
  static last(): FakeEventSource {
    const source = FakeEventSource.opened.at(-1);
    assert(source, "no EventSource was opened");
    return source;
  }
}
