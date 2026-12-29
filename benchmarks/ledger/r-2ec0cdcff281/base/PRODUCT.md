# Reed rollback preview

The sole public operation is Run. It plans a rollback for one repository.
The request supplies a current organization delay and a nullable current
repository override. The snapshots array is nonempty, ordered by strictly
increasing positive number, and contains the requested target. The next
number is greater than every existing number. All delays are integer days
from 0 through 30. A null override inherits the organization value.

Each snapshot stores both the repository override and the organization
value at capture time. Rollback restores the repository's original override
including its null state. Its effective delay uses the current organization
value when the override is null. Zero is an explicit value.

Return the restored override, effective delay, an undo override equal to
the raw pre-rollback override and the list of available history numbers in
ascending order. The new undo point follows all existing snapshots.
Rollback preserves snapshots captured after the chosen one. Leave all
input records untouched.
