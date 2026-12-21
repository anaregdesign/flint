"""Finite progress evidence for the two normal event partitions in the smoke."""

from dataclasses import dataclass
import sys


@dataclass(frozen=True)
class Sample:
    baseline: int
    submitted: int
    terminal: int
    high: int
    settled: int
    acked: int
    first: int
    retry: int

    def complete(self):
        return (self.baseline >= 0 and self.submitted == self.terminal > 0
                and self.high == self.settled == self.acked == self.baseline + self.submitted
                and 0 < self.first < self.retry)


def progressed(a, b):
    return (a.complete() and b.complete()
            and a.first < b.retry and b.first < a.retry)


if __name__ == "__main__":
    seen = set()
    accepted = 0
    for line in sys.stdin:
        *fields, expected = line.split()
        if len(fields) != 16 or expected not in ("true", "false") or tuple(fields) in seen:
            sys.exit("Invalid or duplicate partition progress vector")
        seen.add(tuple(fields))
        result = progressed(Sample(*map(int, fields[:8])), Sample(*map(int, fields[8:])))
        if result != (expected == "true"):
            sys.exit(f"Partition evidence mismatch for {fields}")
        accepted += int(result)
    if len(seen) != 100 or accepted != 7:
        sys.exit("Missing partition evidence or positive cases")
    print("Checked 100 partition progress vectors")
