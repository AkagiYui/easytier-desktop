//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>
#import <Security/Security.h>
#include <launch.h>
#include <bsm/libbsm.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <fcntl.h>
#include <unistd.h>
#include <libproc.h>

static SMAppService *networkService(void) {
    return [SMAppService daemonServiceWithPlistName:@"com.easytier.desktop.network.plist"];
}

int et_status(void) {
    @autoreleasepool { return (int)networkService().status; }
}

int et_register(int remove) {
    @autoreleasepool {
        NSError *error = nil;
        BOOL ok = remove ? [networkService() unregisterAndReturnError:&error]
                         : [networkService() registerAndReturnError:&error];
        return ok ? 0 : (error.code ? (int)error.code : -1);
    }
}

void et_settings(void) {
    @autoreleasepool { [SMAppService openSystemSettingsLoginItems]; }
}

int et_listener(int *fd) {
    int *fds = NULL;
    size_t count = 0;
    int rc = launch_activate_socket("Session", &fds, &count);
    if (rc) return rc;
    if (count != 1 || fcntl(fds[0], F_SETFD, FD_CLOEXEC) != 0) {
        for (size_t i=0; i<count; i++) close(fds[i]);
        rc = EINVAL;
    } else {
        *fd = fds[0];
    }
    free(fds);
    return rc;
}

// Bind the peer to this build's Developer ID team, not just a bundle ID,
// claimed UID or PID. Derive the team from our own running signed code.
static OSStatus requirement(NSString *identifier, SecRequirementRef *result) {
    SecCodeRef selfCode = NULL;
    CFDictionaryRef info = NULL;
    OSStatus rc = SecCodeCopySelf(kSecCSDefaultFlags, &selfCode);
    if (rc) return rc;
    rc = SecCodeCopySigningInformation(selfCode, kSecCSSigningInformation, &info);
    CFRelease(selfCode);
    if (rc) return rc;
    NSString *team = [(NSDictionary *)info objectForKey:(NSString *)kSecCodeInfoTeamIdentifier];
    if (team.length != 10 || [team rangeOfCharacterFromSet:
        [[NSCharacterSet characterSetWithCharactersInString:@"ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"] invertedSet]].location != NSNotFound) {
        CFRelease(info);
        return errSecCSReqFailed;
    }
    NSString *expression = [NSString stringWithFormat:
        @"anchor apple generic and identifier \"%@\" and certificate leaf[subject.OU] = \"%@\" "
        @"and certificate 1[field.1.2.840.113635.100.6.2.6] exists "
        @"and certificate leaf[field.1.2.840.113635.100.6.1.13] exists", identifier, team];
    CFRelease(info);
    return SecRequirementCreateWithString((CFStringRef)expression, kSecCSDefaultFlags, result);
}

int et_check_bundle(void) {
    @autoreleasepool {
        NSURL *bundle = [NSBundle mainBundle].bundleURL;
        NSURL *plist = [bundle URLByAppendingPathComponent:@"Contents/Library/LaunchDaemons/com.easytier.desktop.network.plist"];
        NSDictionary *job = [NSDictionary dictionaryWithContentsOfURL:plist error:NULL];
        if (![job[@"Label"] isEqualToString:@"com.easytier.desktop.network"] ||
            ![job[@"BundleProgram"] isEqualToString:@"Contents/Helpers/EasyTierHelper"] ||
            ![job[@"Sockets"][@"Session"][@"SockPathName"] isEqualToString:@"/var/run/com.easytier.desktop.network.sock"]) return -5;
        NSURL *url = [bundle URLByAppendingPathComponent:@"Contents/Helpers/EasyTierHelper"];
        SecRequirementRef req = NULL;
        SecStaticCodeRef code = NULL;
        OSStatus rc = requirement(@"com.easytier.desktop.network", &req);
        if (!rc) rc = SecStaticCodeCreateWithPath((CFURLRef)url, kSecCSDefaultFlags, &code);
        if (!rc) rc = SecStaticCodeCheckValidity(code, kSecCSStrictValidate, req);
        if (code) CFRelease(code);
        if (req) CFRelease(req);
        return rc;
    }
}

// Fetch the audit token from the accepted socket, never from caller data.
int et_peer(int fd, int *pid, unsigned int *uid) {
    @autoreleasepool {
        audit_token_t token;
        socklen_t len = sizeof(token);
        if (getsockopt(fd, SOL_LOCAL, LOCAL_PEERTOKEN, &token, &len) || len != sizeof(token)) return -1;
        *pid = audit_token_to_pid(token);
        *uid = audit_token_to_euid(token);
        if (*pid < 2 || !*uid || *uid != audit_token_to_ruid(token)) return -2;
        NSDictionary *attrs = @{(NSString *)kSecGuestAttributeAudit: [NSData dataWithBytes:&token length:sizeof(token)]};
        SecCodeRef guest = NULL;
        SecRequirementRef req = NULL;
        OSStatus rc = SecCodeCopyGuestWithAttributes(NULL, (CFDictionaryRef)attrs, kSecCSDefaultFlags, &guest);
        if (!rc) rc = requirement(@"com.easytier.desktop", &req);
        if (!rc) rc = SecCodeCheckValidity(guest, kSecCSDefaultFlags, req);
        if (req) CFRelease(req);
        if (guest) CFRelease(guest);
        if (!rc) {
            // A second, older copy of the app must not own this daemon.
            char here[PROC_PIDPATHINFO_MAXSIZE], peer[PROC_PIDPATHINFO_MAXSIZE];
            if (proc_pidpath(getpid(), here, sizeof(here)) <= 0 ||
                proc_pidpath(*pid, peer, sizeof(peer)) <= 0) return -3;
            NSString *contents = [[[NSString stringWithUTF8String:here]
                                   stringByDeletingLastPathComponent] stringByDeletingLastPathComponent];
            NSString *gui = [contents stringByAppendingPathComponent:@"MacOS/EasyTier Desktop"];
            if (![gui isEqualToString:[NSString stringWithUTF8String:peer]]) return -4;
        }
        return rc;
    }
}
