// Package nexuscore is the cgo boundary to the required Rust engine.
package nexuscore

/*
#cgo CFLAGS: -I${SRCDIR}/../nexus-core/include
#cgo LDFLAGS: -L${SRCDIR}/../nexus-core/target/release -lnexus_core
#cgo linux LDFLAGS: -ldl -lpthread -lm -lrt -lutil
#cgo darwin LDFLAGS: -lm
#cgo windows LDFLAGS: -lws2_32 -luserenv -lbcrypt -lntdll -ladvapi32 -lkernel32 -lgcc_eh -lpthread
#if !__has_include("archive_id.h")
#error "Rust archive not prepared; run make build-native first"
#else
#include "archive_id.h"
// Go does not track changes to external static libraries in its build cache.
// Incorporate the archive digest in this package's object when it changes.
static const char nexus_archive_id[] __attribute__((used)) = NEXUS_CORE_ARCHIVE_SHA256;
#endif
*/
import "C"
