/**
 * Tests for the async test helpers: `deferred`, the promise a test settles by
 * hand, `nth`, which reads one recorded call, and `flush`, which lets settled
 * promises and their renders run.
 *
 * Scenarios and the attributes each one checks:
 * 1. A deferred is pending until the test settles it: whether a `then`
 *    callback has run after a microtask turn (no), and the value the promise
 *    fulfils with once `resolve` is called (the very value).
 * 2. `reject` rejects with the very reason: the rejection's identity.
 * 3. A second settlement is ignored: the fulfilled value after `resolve`,
 *    then `resolve` again and `reject`.
 * 4. Each call makes its own promise: settling one deferred leaves another
 *    pending (its `then` callback has not run).
 * 5. `nth` returns the entry at the index: the identity of the first and of
 *    the last entry.
 * 6. `nth` fails for a call that never happened, naming it: the thrown
 *    error's class and `message`, past the end of a list and on an empty one.
 * 7. `nth` treats an `undefined` entry as missing: the thrown `message`.
 * 8. `flush` runs what settled promises queued, a chain of `then`s and a
 *    zero-delay timer included: the order the callbacks ran in.
 * 9. `flush` applies the render a settled promise causes: a hook's state
 *    before (the first value) and after (the value set from the promise).
 *
 * Out of scope: the tests that use these helpers, each in its own directory.
 */
import { renderHook } from "@testing-library/react";
import { useEffect, useState } from "react";
import { describe, expect, it } from "vitest";

import { deferred, flush, nth } from "./async";

describe("deferred", () => {
  it("stays pending until the test resolves it, then fulfils with that value", async () => {
    // Asserts: whether a then callback ran after a microtask turn; the fulfilled value.
    const answer = deferred<{ id: string }>();
    const value = { id: "m-1" };
    let settled = false;
    void answer.promise.then(() => {
      settled = true;
    });

    await Promise.resolve();

    expect(settled).toBe(false);

    answer.resolve(value);

    await expect(answer.promise).resolves.toBe(value);
    expect(settled).toBe(true);
  });

  it("rejects with the very reason the test gives", async () => {
    // Asserts: the rejection's identity.
    const answer = deferred<string>();
    const reason = new TypeError("offline");

    answer.reject(reason);

    await expect(answer.promise).rejects.toBe(reason);
  });

  it("ignores a second settlement", async () => {
    // Asserts: the fulfilled value after resolve, a second resolve and a reject.
    const answer = deferred<string>();

    answer.resolve("first");
    answer.resolve("second");
    answer.reject(new Error("late"));

    await expect(answer.promise).resolves.toBe("first");
  });

  it("makes a promise of its own on every call", async () => {
    // Asserts: the first deferred's value; whether the second's then callback ran.
    const first = deferred<string>();
    const second = deferred<string>();
    let secondSettled = false;
    void second.promise.then(() => {
      secondSettled = true;
    });

    first.resolve("one");

    await expect(first.promise).resolves.toBe("one");
    expect(secondSettled).toBe(false);
  });
});

describe("nth", () => {
  it("returns the entry at the index", () => {
    // Asserts: the identity of the first and of the last entry.
    const first = deferred<string>();
    const last = deferred<string>();
    const list = [first, deferred<string>(), last];

    expect(nth(list, 0)).toBe(first);
    expect(nth(list, 2)).toBe(last);
  });

  it.each([
    { label: "past the end of a list", list: ["a", "b"], index: 2 },
    { label: "on an empty list", list: [], index: 0 },
  ])(
    "throws naming the call when it is $label",
    ({ list, index }: { list: string[]; index: number }) => {
      // Asserts: the thrown error's class and message.
      expect(() => nth(list, index)).toThrow(
        new Error(`expected call #${index} to have been made`),
      );
    },
  );

  it("treats an undefined entry as a call that never happened", () => {
    // Asserts: the thrown error's message.
    expect(() => nth(["a", undefined], 1)).toThrow(
      new Error("expected call #1 to have been made"),
    );
  });
});

describe("flush", () => {
  it("runs what settled promises queued, a chain of thens and a zero-delay timer included", async () => {
    // Asserts: the order the callbacks ran in.
    const ran: string[] = [];
    void Promise.resolve()
      .then(() => ran.push("first then"))
      .then(() => ran.push("second then"))
      .then(() => ran.push("third then"));
    setTimeout(() => ran.push("timer"), 0);

    expect(ran).toEqual([]);

    await flush();

    expect(ran).toEqual(["first then", "second then", "third then", "timer"]);
  });

  it("applies the render a settled promise causes", async () => {
    // Asserts: the hook's state before and after.
    const { result } = renderHook(() => {
      const [state, setState] = useState("loading");
      useEffect(() => {
        void Promise.resolve().then(() => setState("ready"));
      }, []);
      return state;
    });

    expect(result.current).toBe("loading");

    await flush();

    expect(result.current).toBe("ready");
  });
});
