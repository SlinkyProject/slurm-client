## v1.2.6

### Fixed

- GO-2026-7037 GO-2026-7038 GO-2026-7039 GO-2026-7049 GO-2026-7051 GO-2026-7051
  GO-2026-7052 GO-2026-7052.

## v1.2.5

### Fixed

- GO-2026-6769 GO-2026-6783 GO-2026-6785 GO-2026-6789 GO-2026-6795 GO-2026-6800
  GO-2026-6804.
- GO-2026-6859.

## v1.2.4

### Fixed

- GO-2026-6629.
- GO-2026-6599 GO-2026-6600 GO-2026-6603 GO-2026-6603 GO-2026-6604 GO-2026-6605
  GO-2026-6607 GO-2026-6608 GO-2026-6609 GO-2026-6610 GO-2026-6610 GO-2026-6611
  GO-2026-6611 GO-2026-6612 GO-2026-6612 GO-2026-6613 GO-2026-6617 GO-2026-6617.
- GO-2026-6809.
- GO-2026-6860 GO-2026-6866.

## v1.2.3

### Added

- Expand Slurm host lists with correct padding and ordering.
- Compress host lists while preserving node names and ordering.

### Fixed

- Drastically improved performance of new type pattern object creation from
  Slurm API.

## v1.2.2

### Fixed

- GO-2026-4970 GO-2026-5856 GO-2026-5942 GO-2026-5970.
- GO-2026-5026 GO-2026-5942 GO-2026-5972 GO-2026-6088 GO-2026-6089 GO-2026-6090
  GO-2026-6091 GO-2026-6218.
- GO-2026-6095 GO-2026-6112 GO-2026-6274 GO-2026-6275.
- Fix setting duplicate ContentType on POST requests.

## v1.2.1

### Fixed

- Fix security vulnerabilities.
- Clear syncErrorGet map entry on cache sync.

## v1.2.0

## v1.2.0-rc1

### Added

- Added test cases for reservation create, update, and delete methods.
- Added v0045 API.

### Fixed

- Updated moby/buildkit to v0.28.1 to address CVE-2026-33747.
- GO-2026-4864 GO-2026-4865 GO-2026-4866 GO-2026-4869 GO-2026-4870 GO-2026-4946
  GO-2026-4947.
- GO-2026-5005 GO-2026-5006 GO-2026-5013 GO-2026-5014 GO-2026-5015 GO-2026-5016
  GO-2026-5017 GO-2026-5018 GO-2026-5019 GO-2026-5020 GO-2026-5021 GO-2026-5023
  GO-2026-5024 GO-2026-5025 GO-2026-5026 GO-2026-5027 GO-2026-5028 GO-2026-5029
  GO-2026-5030 GO-2026-5033.
- CVE-2026-46680.
- CWE-168.
- GO-2026-5037 GO-2026-5038 GO-2026-5039.
- Fixed cases where a full buffered informer cache sync request channel would
  cause deadlock.
- Fix informerCache Get() and List() methods to avoid a possible hang when
  context is cancelled while waiting to write to sync channels.

### Changed

- Upgraded testcontainers-go to v0.42.0. This removes come direct dependencies
  of docker/docker and also addresses CVE-2026-39882 and CVE-2026-39883 by
  indirectly updating opentelemetry.

### Removed

- Removed v0041 API.
