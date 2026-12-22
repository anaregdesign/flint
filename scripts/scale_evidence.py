"""Check sanitized finite observations against the same predicates as Flint.Scale."""

from dataclasses import dataclass
import sys


@dataclass(frozen=True)
class Operation:
    expected: int
    actual: int
    partition: int
    offset: int
    attempts: int
    terminal: int
    action: int
    first: int
    finished: int


def accept(n, limit, peak, deadline, ops):
    return (
        n > 0 and 0 < peak <= limit
        and len({op.expected for op in ops}) == len(ops)
        and len({op.action for op in ops}) == len(ops)
        and len({(op.partition, op.offset) for op in ops}) == len(ops)
        and all(op.expected == op.actual and 0 <= op.partition < n and op.offset >= 0
                and op.attempts > 1 and op.terminal == 1 and op.action > 0
                and 0 < op.first <= op.finished < deadline for op in ops)
        and {op.partition for op in ops} == set(range(n))
    )


def timed(before, after, start, checked, worker, graph, first, fifth, deadline, ids):
    return (before > 0 and before == after
            and 0 <= start <= checked <= worker <= graph <= first <= fifth < deadline
            and len(ids) == len(set(ids)) == 5)


def recipients(expected, actual):
    return len(expected) == len(set(expected)) == 5 and expected == actual


def numbers(text):
    return [int(cell) for cell in text.split(",")] if text else []


def compare(rows):
    count = 0
    seen = set()
    for line in rows:
        category, params, values, expected = line.rstrip("\n").split("\t")
        if category == "ops":
            ops = [Operation(*numbers(v)) for v in values.split(";") if v]
            result = accept(*numbers(params), ops)
        elif category == "grants":
            result = recipients(numbers(params), numbers(values))
        elif category == "clock":
            result = timed(*numbers(params), numbers(values))
        else:
            raise ValueError(category)
        if str(result).lower() != expected:
            raise ValueError(f"Oracle mismatch at {line!r}")
        seen.add((category, result))
        count += 1
    if count != 473 or len(seen) != 6:
        raise ValueError("missing scale traces")
    print(f"Checked {count} scale traces, including invalid timing and offset evidence.")


if __name__ == "__main__":
    compare(sys.stdin)
