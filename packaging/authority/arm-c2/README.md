# ARM-01C2 disposable boundary proof

This is a test-only entry point, used by the Authority artifact smoke after
ARM-01C1. The parent Authority image continues to contain neither sudo nor
a helper. This derivative is local to the transient runner and is not
published. Its two static binaries implement only a typed inert probe.
The valid sample is one length-prefixed probe followed by write half-close;
its reply reports only the kernel-observed fixed UID/GID and helper PID.
The stale sample is an invalid synthetic probe, not authorization evidence.

The fixture uses real Bookworm OpenSSH and sudo in a separate container with
network mode none (loopback SSH), no mounted files and no privileged mode.
The SSH key is generated strictly for this fixture. The helper does not link
the Dot CLI, DB code, authority credentials, or a key reader/writer. This
means it cannot prove future production helper admission checks; actual
management configuration/enrollment/DB fencing remains in the C1 regression
and in the C3 requirements. This probe does not enable remote key capability.

Check the artifact job for the exact `DOT_ARM_C2_INERT_BOUNDARY` marker.
An unsuccessful or missing marker is not a passed gate. The cancellation case
observes a real root helper independently before closing the caller's SSH
stdin, and then requires the sudo process to be reaped and no residual helper.
The timeout also requires supervised reaping. Abrupt process loss is bounded
by the helper socket timeout; a later real writer cannot assume any interrupted
mutation was rejected. Do not start C3 without independent acceptance.
