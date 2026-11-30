"""Unit tests for the DataHub client factory.

pyqwest bakes the certificate bytes into the transport at construction, so the
only way a rotated leaf reaches the wire is a rebuild. pki-agent rotates well
inside this process's uptime, which makes "never rebuild" a relay that dies
once a day for a reason nothing logs.
"""

from __future__ import annotations

import datetime
import os
import ssl
from pathlib import Path
from typing import cast

import pytest
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.x509.oid import NameOID

from acolyte.driver.datahub_client import DataHubClientFactory
from acolyte.gen.proto.services.datahub.v1.datahub_connect import DataHubServiceClient

EXPECTED_REBUILT_CLIENT_COUNT = 2


class _RecordingFactory(DataHubClientFactory):
    """Counts rebuilds without touching TLS — the real _build needs a
    CA-issued leaf and a listening peer."""

    def __init__(self, *args: object, **kwargs: object) -> None:
        self.builds = 0
        super().__init__(*args, **kwargs)  # type: ignore[arg-type]

    def _build(self) -> DataHubServiceClient:
        self.builds += 1
        return cast("DataHubServiceClient", object())


def _material(tmp_path: Path) -> tuple[str, str, str]:
    cert, key, ca = tmp_path / "cert.pem", tmp_path / "key.pem", tmp_path / "ca.pem"
    for path in (cert, key, ca):
        path.write_text("pem")
    return str(cert), str(key), str(ca)


def _factory(tmp_path: Path) -> _RecordingFactory:
    cert, key, ca = _material(tmp_path)
    return _RecordingFactory(
        base_url="https://alt-data-hub:9443",
        cert_file=cert,
        key_file=key,
        ca_file=ca,
    )


def test_get_before_open_is_an_error(tmp_path: Path) -> None:
    factory = _factory(tmp_path)
    with pytest.raises(RuntimeError, match="open"):
        factory.get()
    assert factory.builds == 0


def test_the_client_is_built_once_and_reused(tmp_path: Path) -> None:
    factory = _factory(tmp_path)
    factory.open()
    first = factory.get()
    assert factory.get() is first
    assert factory.builds == 1


def test_a_rotated_leaf_triggers_a_rebuild(tmp_path: Path) -> None:
    factory = _factory(tmp_path)
    factory.open()
    first = factory.get()

    cert = tmp_path / "cert.pem"
    cert.write_text("rotated")
    os.utime(cert, (2_000_000_000, 2_000_000_000))

    second = factory.get()
    assert second is not first
    assert factory.builds == EXPECTED_REBUILT_CLIENT_COUNT


def test_a_failed_rebuild_keeps_serving_the_previous_client(tmp_path: Path) -> None:
    class _BreakingFactory(_RecordingFactory):
        def _build(self) -> DataHubServiceClient:
            if self.builds >= 1:
                self.builds += 1
                msg = "truncated during rotation"
                raise OSError(msg)
            return super()._build()

    cert, key, ca = _material(tmp_path)
    factory = _BreakingFactory(base_url="https://alt-data-hub:9443", cert_file=cert, key_file=key, ca_file=ca)
    factory.open()
    first = factory.get()

    Path(cert).write_text("half-written")
    os.utime(cert, (2_000_000_000, 2_000_000_000))

    assert factory.get() is first


def test_construction_reads_no_certificate_files(tmp_path: Path) -> None:
    factory = _RecordingFactory(
        base_url="https://alt-data-hub:9443",
        cert_file=str(tmp_path / "missing-cert.pem"),
        key_file=str(tmp_path / "missing-key.pem"),
        ca_file=str(tmp_path / "missing-ca.pem"),
    )
    assert factory.builds == 0


def test_open_builds_the_client_and_get_reuses_it(tmp_path: Path) -> None:
    factory = _factory(tmp_path)
    factory.open()
    assert factory.builds == 1
    factory.get()
    assert factory.builds == 1


def test_open_fails_when_the_material_is_unreadable(tmp_path: Path) -> None:
    factory = DataHubClientFactory(
        base_url="https://alt-data-hub:9443",
        cert_file=str(tmp_path / "missing-cert.pem"),
        key_file=str(tmp_path / "missing-key.pem"),
        ca_file=str(tmp_path / "missing-ca.pem"),
    )
    with pytest.raises(OSError, match="missing-cert"):
        factory.open()


def _name(common_name: str) -> x509.Name:
    return x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, common_name)])


def _certificate(
    subject: str, key: ec.EllipticCurvePrivateKey, issuer: str, signer: ec.EllipticCurvePrivateKey, *, ca: bool
) -> bytes:
    now = datetime.datetime.now(datetime.UTC)
    cert = (
        x509.CertificateBuilder()
        .subject_name(_name(subject))
        .issuer_name(_name(issuer))
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - datetime.timedelta(minutes=1))
        .not_valid_after(now + datetime.timedelta(hours=1))
        .add_extension(x509.BasicConstraints(ca=ca, path_length=None), critical=True)
        .sign(signer, hashes.SHA256())
    )
    return cert.public_bytes(serialization.Encoding.PEM)


def _key_pem(key: ec.EllipticCurvePrivateKey) -> bytes:
    return key.private_bytes(
        serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()
    )


def _pki(tmp_path: Path) -> tuple[Path, Path, Path, bytes]:
    """A throwaway CA, a leaf it signed, and the PEM of a second key that matches no certificate."""
    ca_key, leaf_key, other_key = (ec.generate_private_key(ec.SECP256R1()) for _ in range(3))
    ca = tmp_path / "ca.pem"
    cert = tmp_path / "cert.pem"
    key = tmp_path / "key.pem"
    ca.write_bytes(_certificate("Example Test CA", ca_key, "Example Test CA", ca_key, ca=True))
    cert.write_bytes(_certificate("acolyte-orchestrator", leaf_key, "Example Test CA", ca_key, ca=False))
    key.write_bytes(_key_pem(leaf_key))
    return cert, key, ca, _key_pem(other_key)


def _real_factory(cert: Path, key: Path, ca: Path) -> DataHubClientFactory:
    return DataHubClientFactory(
        base_url="https://alt-data-hub:9443", cert_file=str(cert), key_file=str(key), ca_file=str(ca)
    )


def test_open_accepts_a_leaf_with_its_key_and_the_ca_that_signed_it(tmp_path: Path) -> None:
    cert, key, ca, _ = _pki(tmp_path)
    factory = _real_factory(cert, key, ca)
    factory.open()
    assert factory.get() is not None


def test_open_fails_when_the_key_does_not_match_the_certificate(tmp_path: Path) -> None:
    cert, key, ca, other_key = _pki(tmp_path)
    key.write_bytes(other_key)
    with pytest.raises(ssl.SSLError):
        _real_factory(cert, key, ca).open()


def test_open_fails_when_the_certificate_and_the_key_are_swapped(tmp_path: Path) -> None:
    cert, key, ca, _ = _pki(tmp_path)
    cert_pem, key_pem = cert.read_bytes(), key.read_bytes()
    cert.write_bytes(key_pem)
    key.write_bytes(cert_pem)
    with pytest.raises(ssl.SSLError):
        _real_factory(cert, key, ca).open()


def test_open_fails_when_the_ca_bundle_holds_no_certificate(tmp_path: Path) -> None:
    cert, key, ca, _ = _pki(tmp_path)
    ca.write_text("not a certificate")
    with pytest.raises(ssl.SSLError):
        _real_factory(cert, key, ca).open()


def test_a_rotation_that_leaves_a_mismatched_pair_keeps_the_previous_client(tmp_path: Path) -> None:
    cert, key, ca, other_key = _pki(tmp_path)
    factory = _real_factory(cert, key, ca)
    factory.open()
    first = factory.get()

    key.write_bytes(other_key)
    os.utime(key, (2_000_000_000, 2_000_000_000))

    assert factory.get() is first


def test_open_fails_at_once_for_an_encrypted_private_key(tmp_path: Path) -> None:
    cert, key, ca, _ = _pki(tmp_path)
    private = serialization.load_pem_private_key(key.read_bytes(), password=None)
    key.write_bytes(
        private.private_bytes(
            serialization.Encoding.PEM,
            serialization.PrivateFormat.PKCS8,
            serialization.BestAvailableEncryption(b"example-passphrase"),
        )
    )
    with pytest.raises(ssl.SSLError):
        _real_factory(cert, key, ca).open()


def test_the_material_that_is_verified_is_the_material_the_transport_receives(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    cert, key, ca, other_key = _pki(tmp_path)
    good_key = key.read_bytes()
    key.write_bytes(other_key)
    read_bytes = Path.read_bytes

    def rotate_after_the_bytes_are_read(self: Path) -> bytes:
        data = read_bytes(self)
        if self == ca:
            key.write_bytes(good_key)
        return data

    monkeypatch.setattr(Path, "read_bytes", rotate_after_the_bytes_are_read)
    with pytest.raises(ssl.SSLError):
        _real_factory(cert, key, ca).open()


def test_a_leaf_rotated_while_the_material_is_being_read_is_picked_up_by_the_next_call(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    cert, key, ca, _ = _pki(tmp_path)
    read_bytes = Path.read_bytes

    def rotate_after_the_bytes_are_read(self: Path) -> bytes:
        data = read_bytes(self)
        if self == ca:
            os.utime(key, (2_000_000_000, 2_000_000_000))
        return data

    monkeypatch.setattr(Path, "read_bytes", rotate_after_the_bytes_are_read)

    class _CountingFactory(DataHubClientFactory):
        builds = 0

        def _build(self) -> DataHubServiceClient:
            self.builds += 1
            return super()._build()

    factory = _CountingFactory(
        base_url="https://alt-data-hub:9443", cert_file=str(cert), key_file=str(key), ca_file=str(ca)
    )
    factory.open()
    factory.get()

    assert factory.builds == EXPECTED_REBUILT_CLIENT_COUNT
