package oauth

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#cgo CFLAGS: -Wno-deprecated-declarations
#include <Security/Security.h>
#include <stdlib.h>

// 所有查询只匹配指定钥匙串。禁止交互，锁定时连缺失和删除也必须报告失败。
static OSStatus item(SecKeychainRef chain, const char *account, CFDataRef *out, void *bytes, long size) {
 SecKeychainStatus flags;
 OSStatus status = SecKeychainGetStatus(chain, &flags);
 if (status) return status;
 if (!(flags & kSecUnlockStateStatus)) return errSecInteractionNotAllowed;
 CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 CFStringRef name = CFStringCreateWithCString(NULL,account,kCFStringEncodingUTF8);
 CFArrayRef list = CFArrayCreate(NULL,(const void **)&chain,1,&kCFTypeArrayCallBacks);
 CFDictionarySetValue(q,kSecClass,kSecClassGenericPassword);
 CFDictionarySetValue(q,kSecAttrService,CFSTR("com.dimon.kitmesh.mcp.oauth"));
 CFDictionarySetValue(q,kSecAttrAccount,name);
 CFDictionarySetValue(q,kSecMatchSearchList,list);
 CFDictionarySetValue(q,kSecUseAuthenticationUI,kSecUseAuthenticationUIFail);
 if (out) {
   CFDictionarySetValue(q,kSecReturnData,kCFBooleanTrue);
   status = SecItemCopyMatching(q,(CFTypeRef *)out);
 } else if (!size) {
   status = SecItemDelete(q);
 } else {
   CFDataRef data = CFDataCreate(NULL,bytes,size);
   const void *key = kSecValueData;
   CFDictionaryRef changes = CFDictionaryCreate(NULL,&key,(const void **)&data,1,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
   status = SecItemUpdate(q,changes);
   if (status == errSecItemNotFound) {
     CFDictionaryRemoveValue(q,kSecMatchSearchList);
     CFDictionarySetValue(q,kSecUseKeychain,chain);
     CFDictionarySetValue(q,kSecValueData,data);
     status = SecItemAdd(q,NULL);
   }
   CFRelease(changes);
   CFRelease(data);
 }
 CFRelease(list);
 CFRelease(name);
 CFRelease(q);
 return status;
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"reflect"
	"unsafe"
)

type keychainStore struct {
	account string
	chain   C.SecKeychainRef
}

// NewKeychainStore 按授权目标隔离。生产调用在每次操作时取得当前默认钥匙串。
func NewKeychainStore(account string) CredentialStore { return keychainStore{account: account} }

func (s keychainStore) item(out *C.CFDataRef, data []byte) error {
	chain := s.chain
	if chain == 0 {
		if C.SecKeychainCopyDefault(&chain) != 0 {
			return ErrStore
		}
		defer C.CFRelease(C.CFTypeRef(chain))
	}
	account := C.CString(s.account)
	defer C.free(unsafe.Pointer(account))
	status := C.item(chain, account, out, unsafe.Pointer(unsafe.SliceData(data)), C.long(len(data)))
	if status != 0 && !(status == C.errSecItemNotFound && len(data) == 0) {
		return ErrStore
	}
	return nil
}

func (s keychainStore) Load(context.Context) (Credentials, error) {
	var data C.CFDataRef
	if err := s.item(&data, nil); err != nil || data == 0 {
		return Credentials{}, err
	}
	defer C.CFRelease(C.CFTypeRef(data))
	var c Credentials
	if json.Unmarshal(C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(C.CFDataGetLength(data))), &c) != nil {
		return Credentials{}, ErrStore
	}
	return c, nil
}

func (s keychainStore) Replace(_ context.Context, c Credentials) error {
	if reflect.DeepEqual(c, Credentials{}) {
		return s.item(nil, nil)
	}
	data, err := json.Marshal(c)
	if err != nil {
		return ErrStore
	}
	return s.item(nil, data)
}

// 隔离测试只使用显式创建的临时钥匙串。创建失败时不提供存储。
func temporaryChain(path, password string) (keychainStore, func() bool, func() bool, error) {
	p, pw := C.CString(path), C.CString(password)
	defer C.free(unsafe.Pointer(p))
	defer C.free(unsafe.Pointer(pw))
	var chain C.SecKeychainRef
	if C.SecKeychainCreate(p, C.UInt32(len(password)), unsafe.Pointer(pw), 0, 0, &chain) != 0 || chain == 0 {
		return keychainStore{}, nil, nil, ErrStore
	}
	return keychainStore{"synthetic", chain}, func() bool { return C.SecKeychainLock(chain) == 0 }, func() bool {
		defer C.CFRelease(C.CFTypeRef(chain))
		return C.SecKeychainDelete(chain) == 0
	}, nil
}
