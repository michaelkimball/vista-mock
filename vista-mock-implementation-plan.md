# VistA Mock Server — Standalone Implementation Plan

## Overview

This document is a self-contained implementation guide for a **lightweight VistA mock server** written in Go. It is written so that an agent or developer with **no access to the source repository** can implement the mock from scratch, using only this document.

The mock serves two independent TCP protocols used by the VEText application to communicate with VistA:

| Service | Protocol | Default Port | Used For |
|---|---|---|---|
| **VistaLink** | XML framing over TCP | `9096` | ~90% of RPC calls (DDR, SDEC, ORWPT, etc.) |
| **Classic RPC Broker** | XWB binary framing over TCP | `19205` | `getRpcBroker()` path in `ClinicalDataServiceImpl` |
| **Log viewer** | HTTP | `8876` | Developer RPC request log |

A YAML config file drives all RPC responses, making it trivial to add, override, or vary responses without recompiling.

---

## Repository Structure

```
vista-mock/
├── Dockerfile
├── docker-compose.yml           # top-level compose, or merged into parent
├── go.mod
├── go.sum
├── Makefile
├── main.go                      # starts all three servers
├── config/
│   └── rpcs.yaml                # fixture responses for every RPC
├── internal/
│   ├── config/
│   │   └── config.go            # YAML loader + RPC registry
│   ├── shared/
│   │   └── log.go               # shared request event log (ring buffer)
│   ├── vistalink/
│   │   ├── server.go            # VistaLink TCP listener
│   │   ├── session.go           # per-connection session state machine
│   │   ├── framing.go           # 5-byte length-prefix framing
│   │   ├── xml.go               # XML request parsing + response building
│   │   └── signon.go            # DUZ signon handshake
│   ├── broker/
│   │   ├── server.go            # XWB TCP listener
│   │   ├── session.go           # per-connection session state machine
│   │   ├── framing.go           # XWB packet read/write
│   │   └── signon.go            # XWB signon handshake
│   └── logserver/
│       └── server.go            # HTTP log viewer on port 8876
└── README.md
```

---

## Go Module

**`go.mod`**:
```
module github.com/your-org/vista-mock

go 1.22

require (
    gopkg.in/yaml.v3 v3.0.1
)
```

---

## Configuration File — `config/rpcs.yaml`

This is the heart of the mock. Every RPC the application calls must have an entry. The key is `"<context>/<rpcName>"`. Responses are verbatim strings that the mock returns over the wire.

### Schema

```yaml
# Global settings
settings:
  vistalink_port: 9096     # VistaLink TCP port
  broker_port: 19205       # Classic RPC Broker TCP port
  log_port: 8876           # HTTP log viewer port
  station: "500"           # Station number to accept / report
  log_buffer_size: 500     # Number of RPC calls to keep in memory

# RPC fixtures
rpcs:
  "<CONTEXT>/<RPC NAME>":
    description: "Human-readable description"
    response: |
      <verbatim response string>
    # Optional: array of param-matched responses (checked in order)
    # If none match, 'response' is the fallback.
    conditional:
      - match_param: 1          # 1-based parameter index to match against
        match_value: "12345"    # exact string match
        response: |
          <alternate response>
```

### Full `rpcs.yaml` Fixture File

```yaml
settings:
  vistalink_port: 9096
  broker_port: 19205
  log_port: 8876
  station: "500"
  log_buffer_size: 500

rpcs:

  # ─────────────────────────────────────────────────────────────────
  # DDR LISTER  — CAPRI CONTEXT
  # Response format: packed result
  #   [Data]\r\n
  #   <IEN>^<field1>^<field2>^...\r\n
  # VBStringUtils.piece(line, N)  =>  split on "^", 1-based
  # ─────────────────────────────────────────────────────────────────
  "CAPRI CONTEXT/DDR LISTER":
    description: "FileMan direct read. Dispatches on FILE param inside the array."
    # The mock must inspect the incoming FILE parameter to decide which
    # sub-fixture to return. Implement this as a special handler (see §DDR Dispatch).
    handler: ddr_lister

  # ─────────────────────────────────────────────────────────────────
  # DDR GETS ENTRY  — CAPRI CONTEXT
  # ─────────────────────────────────────────────────────────────────
  "CAPRI CONTEXT/DDR GETS ENTRY":
    description: "FileMan single-record fetch"
    response: |
      [Data]
      1^SAMPLE VALUE^

  # ─────────────────────────────────────────────────────────────────
  # DDR FILER  — CAPRI CONTEXT
  # ─────────────────────────────────────────────────────────────────
  "CAPRI CONTEXT/DDR FILER":
    description: "FileMan record update — success = empty response"
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # ORWPT DIEDON  — OR CPRS GUI CHART
  # Response: "0" = alive, FileMan date string = deceased
  # ─────────────────────────────────────────────────────────────────
  "OR CPRS GUI CHART/ORWPT DIEDON":
    description: "Patient deceased check. Param 1 = patientDfn."
    response: "0"

  # ─────────────────────────────────────────────────────────────────
  # ORWPT SELECT  — OR CPRS GUI CHART
  # Response: single ^-delimited string, 19 pieces (NOT 76)
  # Source comment from ORWPT.SELECT:
  #  ;  1    2   3   4    5      6    7    8       9       10      11  12
  #  ; NAME^SEX^DOB^SSN^LOCIEN^LOCNM^RMBD^CWAD^SENSITIVE^ADMITTED^CONV^SC^
  #  ; 13  14  15  16  17    18     19
  #  ; SC%^ICN^AGE^TS^TSSVC^SIGI^PRONOUN(S)
  # NOTE: Piece 1 is NAME (not DFN). DFN is a parameter, not returned.
  # Does NOT contain phone numbers, addresses, or NOK data.
  # ─────────────────────────────────────────────────────────────────
  "OR CPRS GUI CHART/ORWPT SELECT":
    description: "Patient select/demographics. Param 1 = patientDfn."
    response: "PATIENT,TEST^M^2550601^999-99-9999^501^PRIMARY CARE CLINIC^^^^^1^1^0^1008575678V504122^70^^^^"

  # ─────────────────────────────────────────────────────────────────
  # ORWCV VST  — OR CPRS GUI CHART
  # Response: ARRAY (multiple lines), one element per visit/appt.
  # Each element format (from MUMPS ORWCV.VST):
  #   "A;<fmDatetime>;<locationIEN>^<fmDatetime>^<locationName>^<status>"
  # Prefix: "A" = outpatient appt, "I" = inpatient stay
  # ─────────────────────────────────────────────────────────────────
  "OR CPRS GUI CHART/ORWCV VST":
    description: "Visit/appointment list for patient in date range. Returns array."
    response: "A;3260415.09;501^3260415.09^PRIMARY CARE CLINIC^FUTURE"

  # ─────────────────────────────────────────────────────────────────
  # ORWPT1 PRCARE  — OR CPRS GUI CHART
  # Response: 6-piece ^-delimited string (NOT 4 pieces)
  # Source comment from ORWPT1.PRCARE:
  #   PCT^PCP^Attending^AP^MH Treatment Coordinator/MH Team^Inpatient Provider
  # ─────────────────────────────────────────────────────────────────
  "OR CPRS GUI CHART/ORWPT1 PRCARE":
    description: "Primary care info. Param 1 = patientDfn. Returns 6-piece string."
    response: "PRIMARY CARE TEAM^SMITH,JOHN MD^^JONES,JANE MD^^"

  # ─────────────────────────────────────────────────────────────────
  # SDES GET APPTS BY PATIENT DFN3  — SDECRPC
  # Response: JSON  {"Appointment": [ {...}, ... ]}
  # Params: [patientDfn, startDateANSI, endDateANSI]
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDES GET APPTS BY PATIENT DFN3":
    description: "SDEC appointments for a patient in a date range"
    response: |
      {"Appointment":[{"AppointmentIEN":980001,"AppointmentTypeIEN":9,"AppointmentType":"REGULAR","LengthOfAppt":30,"ResourceIEN":"7001","AppointmentDateTime":"2026-04-15T09:00:00-05:00","StartTimeFM":3260415.09,"Status":"FUTURE","CheckIn":"","CheckInEntered":"","CheckOut":"","CancelDateTime":"","AppointmentCancelled":"","ConsultLink":"","FollowUpVisit":"NO","RequestIEN":"","DesiredDateOfAppointment":"","Note":[],"Patient":{"Name":"PATIENT,TEST","ICN":"1008575678V504122","Last4":9999,"SSN":999999999,"EligibilityIEN":1,"DFN":12345,"DateOfDeath":""},"Resource":{"ClinicIEN":501},"Clinic":{"Division":"DIVISION ONE","StationNumber":"500","Name":"PRIMARY CARE CLINIC","PatientFriendlyName":"Primary Care","PhysicalLocation":"Building 1, Room 101","Telephone":"555-555-1000","TelephoneExtension":"","TimeZone":"US/Central","TimeZoneDetails":[{"Offset":"-05:00","TimeZoneCode":"CDT"},{"Offset":"-06:00","TimeZoneCode":"CST"}]}}]}

  # ─────────────────────────────────────────────────────────────────
  # SDES GET APPT BY APPT IEN  — SDECRPC
  # Response: JSON {"Appointment": [ {...} ]}  (single element)
  # Params: [appointmentIen]
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDES GET APPT BY APPT IEN":
    description: "Single SDEC appointment lookup by IEN"
    response: |
      {"Appointment":[{"AppointmentIEN":980001,"AppointmentTypeIEN":9,"AppointmentType":"REGULAR","LengthOfAppt":30,"ResourceIEN":"7001","AppointmentDateTime":"2026-04-15T09:00:00-05:00","StartTimeFM":3260415.09,"Status":"FUTURE","CheckIn":"","CheckInEntered":"","CheckOut":"","CancelDateTime":"","AppointmentCancelled":"","ConsultLink":"","FollowUpVisit":"NO","RequestIEN":"","DesiredDateOfAppointment":"","Note":[],"Patient":{"Name":"PATIENT,TEST","ICN":"1008575678V504122","Last4":9999,"SSN":999999999,"EligibilityIEN":1,"DFN":12345,"DateOfDeath":""},"Resource":{"ClinicIEN":501},"Clinic":{"Division":"DIVISION ONE","StationNumber":"500","Name":"PRIMARY CARE CLINIC","PatientFriendlyName":"Primary Care","PhysicalLocation":"Building 1, Room 101","Telephone":"555-555-1000","TelephoneExtension":"","TimeZone":"US/Central","TimeZoneDetails":[{"Offset":"-05:00","TimeZoneCode":"CDT"},{"Offset":"-06:00","TimeZoneCode":"CST"}]}}]}

  # ─────────────────────────────────────────────────────────────────
  # SDES GET APPTS BY CLIN IEN 3  — SDECRPC
  # Response: same JSON format as SDES GET APPTS BY PATIENT DFN3
  # Params: [clinicIen, startDateANSI, endDateANSI]
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDES GET APPTS BY CLIN IEN 3":
    description: "SDEC appointments for a clinic in a date range"
    response: |
      {"Appointment":[{"AppointmentIEN":980001,"AppointmentTypeIEN":9,"AppointmentType":"REGULAR","LengthOfAppt":30,"ResourceIEN":"7001","AppointmentDateTime":"2026-04-15T09:00:00-05:00","StartTimeFM":3260415.09,"Status":"FUTURE","CheckIn":"","CheckInEntered":"","CheckOut":"","CancelDateTime":"","AppointmentCancelled":"","ConsultLink":"","FollowUpVisit":"NO","RequestIEN":"","DesiredDateOfAppointment":"","Note":[],"Patient":{"Name":"PATIENT,TEST","ICN":"1008575678V504122","Last4":9999,"SSN":999999999,"EligibilityIEN":1,"DFN":12345,"DateOfDeath":""},"Resource":{"ClinicIEN":501},"Clinic":{"Division":"DIVISION ONE","StationNumber":"500","Name":"PRIMARY CARE CLINIC","PatientFriendlyName":"Primary Care","PhysicalLocation":"Building 1, Room 101","Telephone":"555-555-1000","TelephoneExtension":"","TimeZone":"US/Central","TimeZoneDetails":[{"Offset":"-05:00","TimeZoneCode":"CDT"},{"Offset":"-06:00","TimeZoneCode":"CST"}]}}]}

  # ─────────────────────────────────────────────────────────────────
  # SDES GET CLINIC INFO2  — SDECRPC
  # Response: JSON {"Clinic": { ...flat fields..., "Provider": {...} }}
  # Params: [clinicIen]
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDES GET CLINIC INFO2":
    description: "Clinic metadata"
    response: |
      {"Clinic":{"Abbreviation":"PCC","AllowPatScheduling":"YES","AllowableConsecutiveNoShows":3,"ApptCancelLetter":"","CHAR4":"PC","CancelLetter":"","CheckinCheckoutTime":"","DefaultApptType":"REGULAR","DefaultToPCPractitioner":"NO","DisplayClinicAppt":"YES","StationNumber":"500","DivisionName":"DIVISION ONE","DivisionIEN":"1","ECheckinAllowed":"YES","HolidaySchedule":"","HourClinicDisplayBegins":8,"Inactivate Date":"","IncrementsPerHr":"4","LengthOfAppt":30,"MaxDaysForFutureBooking":365,"MeetsAtThisFacility":"YES","ClinicIEN":"501","ClinicName":"PRIMARY CARE CLINIC","NoShowLetter":"","NoShowLetterIEN":"","NonCountClinic":"NO","OverbooksPerDayMax":2,"PatientFriendlyName":"Primary Care","PhysicalLocation":"Building 1, Room 101","PreApptLetter":"","Principal":"","Reactivate Date":"","ProhibitAccessToClinic":"NO","ReqActionProfiles":"NO","ReqXrayFilms":"NO","Service":"MEDICINE","StopCodeAMISNum":323,"StopCodeName":"PRIMARY CARE/MEDICINE","CreditStopCodeAMISNum":"","CreditStopCodeName":"","Telephone":"555-555-1000","Timezone":"US/Central","VariableApptLength":"NO","WorkloadValidationCheckout":"NO","Provider":{"Name":"SMITH,JOHN MD","DefaultForClinic":"YES"}}}

  # ─────────────────────────────────────────────────────────────────
  # SDES GET INSURANCE VERIFY REQ  — SDECRPC
  # Params: [patientDfn]
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDES GET INSURANCE VERIFY REQ":
    description: "Insurance verification requirements"
    response: |
      {"InsuranceVerification":{"Required":"NO","LastVerified":""}}

  # ─────────────────────────────────────────────────────────────────
  # SDES GET APPT CHECK-IN STEPS 2  — SDECRPC
  # Params: [appointmentIen]
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDES GET APPT CHECK-IN STEPS 2":
    description: "Check-in prerequisite steps"
    response: |
      {"CheckinSteps":[{"StepIEN":1,"StepType":"DEMOGRAPHICS","Required":"YES","Complete":"NO"}]}

  # ─────────────────────────────────────────────────────────────────
  # SDEC ARCLOSE  — SDECRPC
  # Actual params from SDECAR.ARCLOSE (via BLDARR packing):
  #   S1=RequestIEN (pointer to SDEC APPT REQUEST file 409.85)
  #   S2=Disposition (e.g. "REMOVED/NO LONGER NECESSARY", "NN",
  #                   "ENTERED IN ERROR" / "ER", "TRANSFERRED TO EWL" / "TR")
  #   S3=User ID (pointer to NEW PERSON file) — optional
  #   S4=Date Dispositioned in external form — optional
  #   S5=(unused)
  # Response: RET global string. Empty / success prefix = success.
  #   Error: RET starts with "-1^"
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC ARCLOSE":
    description: "Close/disposition an appointment request. S1=requestIEN, S2=disposition."
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # SDEC AROPEN  — SDECRPC
  # Actual params from SDEC.AROPEN → SDECAR.AROPEN:
  #   ARAPP = appointment IEN (pointer to file 409.84, SDEC APPOINTMENT)
  #   ARIEN = appointment request IEN (pointer to file 409.85)
  #   ARDDT = desired date/time (optional)
  # At least one of ARAPP or ARIEN must be provided.
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC AROPEN":
    description: "Re-open appointment request. Params: apptIen, requestIen, desiredDT."
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # SDEC APPSDGET  — SDECRPC
  # Actual params from SDEC.APPSDGET → SDEC55A.APPSDGET:
  #   SDECY (result), MAXREC, LASTSUB, SDBEG, SDEND, NOTEFLG,
  #   SDRES (resource IEN), DFN, SDID, SDIEN
  # This is a generic appointment data fetch from file 409.84.
  # NOT simply a "clinic slots" call — it returns appointment records.
  # Return format: MUMPS global array (not JSON). Returns appointment
  # data rows via SDECY global reference.
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC APPSDGET":
    description: "Appointment data fetch from file 409.84 (SDEC APPOINTMENT)"
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # SDEC APPSLOTS  — SDECRPC
  # Actual params from SDEC.APPSLOTS → SDEC57.APPSLOTS:
  #   SDECY (result), SDECRES (resource IEN), SDECSTART, SDECEND
  # NOTE: 3 input params (resource IEN, start datetime, end datetime)
  # NOT 2 params as originally documented.
  # Return format: MUMPS global array via SDECY reference.
  #   Header row: T00030DATE^T00030START_TIME^T00030END_TIME^I00010AVAILABILITY
  #   Data rows: each slot with date, start, end, availability (0/1)
  # Error rows start with "-1^"
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC APPSLOTS":
    description: "SDEC slot availability. 3 params: resourceIen, startDT, endDT."
    response: "T00030DATE^T00030START_TIME^T00030END_TIME^I00010AVAILABILITY"

  # ─────────────────────────────────────────────────────────────────
  # SDEC ARSET  — SDECRPC
  # Response: empty = success
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC ARSET":
    description: "Set/update appointment resource"
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # SDEC APPADD  — SDECRPC
  # Params (25): see §SDEC APPADD below
  # Response: plain text
  #   Success = empty string (or a string containing neither error keyword)
  #   Error keywords (uppercased): "OVERBOOK"+"ALLOWED", "NO OPEN SLOTS",
  #     "ALREADY SCHEDULED AT THE SAME TIME"
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC APPADD":
    description: "Book a new appointment. Success = empty response."
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # SDEC CHECKIN  — SDECRPC
  # Params (4): sdecApptId, checkinDatetime, "" (SDECCC), providerDfn
  # Response: non-null list = success (empty string suffices)
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC CHECKIN":
    description: "Patient check-in to appointment."
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # SDEC APPDEL  — SDECRPC
  # Params (9): apptIen, status, reason, remarks, cancelDT, cancelledByDuz,
  #             "" (source), reopenFlag, "" (comment hashtags)
  # Response: empty = success;
  #   Error = starts with "T00020ERRORID" + error detail (&#94; = ^)
  # ─────────────────────────────────────────────────────────────────
  "SDECRPC/SDEC APPDEL":
    description: "Cancel/delete appointment. Success = empty response."
    response: ""

  # ─────────────────────────────────────────────────────────────────
  # XWB GET VARIABLE VALUE  — (via MiscVBService / classic broker)
  # Response: value of the requested VistA variable
  # ─────────────────────────────────────────────────────────────────
  "VEHU VIAB CONTEXT/XWB GET VARIABLE VALUE":
    description: "Get a VistA variable (e.g. DT for current FM date)"
    response: "3260401"

# ─────────────────────────────────────────────────────────────────
# DDR LISTER sub-fixtures — dispatched by FILE param
# ─────────────────────────────────────────────────────────────────
ddr_fixtures:

  # File 2 — PATIENT (getPatientInfo, getPhoneNumbers, getPatientZipCodes)
  # Fields: .01E;.02;.03;.033;.09;991.01;.134;.131;.116;991.1;.301;.302
  # Pieces: 1=DFN, 2=Name, 3=Sex, 4=DOB(FM), 5=Age, 6=SSN, 7=ICN,
  #         8=Cell, 9=HomePhone, 10=Zip, 11=ICN(full), 12=SC, 13=SC%
  "2":
    description: "PATIENT file"
    response: |
      [Data]
      12345^PATIENT,TEST^M^2550601^70^999-99-9999^1008575678V504122^555-555-0100^555-867-5309^60601^1008575678V504122^Y^0

  # File 44 — HOSPITAL LOCATION (getLocation)
  # Fields: 2;3;3E;62;99;99.1;2505;2506;20;21;8;2503;1912
  # Pieces: 1=IEN, 2=Type, 3=InstIEN, 4=Site, 5=DisplayClinicAppt(Y/N),
  #         6=Phone, 7=PhoneExt, 8=InactiveDate, 9=ReactivateDate,
  #         10=ECheckin(1/0), 11=PreCheckin(1/0), 12=StopCodeIEN,
  #         13=CreditStopIEN, 14=ApptLength
  "44":
    description: "HOSPITAL LOCATION file (clinic info)"
    response: |
      [Data]
      501^C^4^DIVISION ONE^Y^555-555-1000^^^^^^^^^^1^1^10^10^30

  # File 44.001 — appointment slot index (date dimension)
  "44.001":
    description: "Clinic appointment slots index"
    response: |
      [Data]
      3260415.09

  # File 44.003 — appointment patient subfile
  # Pieces: 1=IFN, 2=PatientDFN, 3=PatientName, 4=Status, 5=CancelFlag,
  #         6=CheckinDT, 7=CheckinBy, 8=CheckoutDT, 9=CheckoutBy, 10=Length
  "44.003":
    description: "Appointment patient subfile"
    response: |
      [Data]
      1^12345^PATIENT,TEST^FUTURE^^^^^^^^^^30

  # File 2.98 — PATIENT APPOINTMENT subfile (getPatientAppointments)
  # Fields: .001E;.01;.01E;3;100
  # Pieces: 1=FMApptDT, 2=ClinicIEN, 3=ClinicName, 4=Status, 5=CurrentStatus
  "2.98":
    description: "Patient appointment subfile"
    response: |
      [Data]
      3260415.09^501^PRIMARY CARE CLINIC^FUTURE^FUTURE

  # File 4 — INSTITUTION (ConfigServiceImpl)
  # Fields: .01;99;800E;802
  "4":
    description: "INSTITUTION file"
    response: |
      [Data]
      1^DIVISION ONE^500^^

  # File 52 — PHARMACY PATIENT
  "52":
    description: "PHARMACY PATIENT file"
    response: |
      [Data]
      12345^LISINOPRIL^

  # File 409.831 — SDM MAS APPOINTMENT (SDEC resource ID)
  "409.831":
    description: "SDM MAS APPOINTMENT — SDEC resource"
    response: |
      [Data]
      7001^501^
```

---

## Protocol 1: VistaLink (XML over TCP)

### Background

VistaLink is the primary connection mechanism. The Java client library (`gov.va.med.vistalink`) connects to a VistA xinetd service that runs `CACHELNX^XOBVTCP`. The entry point on the local Docker image listens on port 18301; production uses port 9096 (configurable via `connectorConfig.xml`).

### Wire Format — Framing

Every VistaLink message (both client→server and server→client) is prefixed with a **5-byte ASCII decimal length field**, zero-padded. The length counts the bytes that follow it.

```
|  0  |  0  |  0  |  4  |  2  |  <42 bytes of XML payload>  |
  5-byte ASCII length                   payload
```

Reader pseudocode:
```
lenBytes = readExactly(conn, 5)
length   = parseInt(lenBytes)
payload  = readExactly(conn, length)
```

Writer pseudocode (Go):
```go
func writeFrame(conn net.Conn, payload []byte) error {
    header := fmt.Sprintf("%05d", len(payload))
    _, err := conn.Write(append([]byte(header), payload...))
    return err
}
```

### Handshake Sequence

The VistaLink handshake is a three-round-trip XML exchange before any application RPC can be called.

#### Step 1 — Client sends `ConnectRequest`

```xml
<?xml version="1.0" encoding="UTF-8"?>
<VistaLink messageType="gov.va.med.vistalink.adapter.spi.VistaLinkDuzConnectRequest"
           xmlns="http://www.va.gov/vistalink/adapter">
  <ConnectRequest>
    <DUZ>100</DUZ>
    <StationNumber>500</StationNumber>
  </ConnectRequest>
</VistaLink>
```

The mock must:
1. Parse `<DUZ>` and `<StationNumber>`.
2. Check station matches configured station (or accept all).
3. Reply with a `ConnectResponse`.

#### Step 1 — Mock replies `ConnectResponse`

```xml
<?xml version="1.0" encoding="UTF-8"?>
<VistaLink messageType="gov.va.med.vistalink.adapter.spi.VistaLinkDuzConnectResponse"
           xmlns="http://www.va.gov/vistalink/adapter">
  <ConnectResponse>
    <Status>0</Status>
    <UserName>PROVIDER,VISTAJS</UserName>
    <DUZ>100</DUZ>
    <GreetingText>Connected to VistA Mock</GreetingText>
  </ConnectResponse>
</VistaLink>
```

#### Step 2 — Client sends RPC context setup (`XWB SET CONTEXT`)

After connecting, the client sends an RPC to set the security context (e.g. `CAPRI CONTEXT`, `OR CPRS GUI CHART`, `SDECRPC`):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<VistaLink messageType="gov.va.med.vistalink.rpc.RpcRequest"
           xmlns="http://www.va.gov/vistalink/rpc">
  <RpcRequest>
    <RpcName>XWB SET CONTEXT</RpcName>
    <RpcContext></RpcContext>
    <Parameters>
      <Parameter type="string">CAPRI CONTEXT</Parameter>
    </Parameters>
  </RpcRequest>
</VistaLink>
```

The mock stores the current context per session and replies:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<VistaLink messageType="gov.va.med.vistalink.rpc.RpcResponse"
           xmlns="http://www.va.gov/vistalink/rpc">
  <RpcResponse>
    <ResultType>string</ResultType>
    <Results>1</Results>
  </RpcResponse>
</VistaLink>
```

#### Step 3 — Client sends application RPC

```xml
<?xml version="1.0" encoding="UTF-8"?>
<VistaLink messageType="gov.va.med.vistalink.rpc.RpcRequest"
           xmlns="http://www.va.gov/vistalink/rpc">
  <RpcRequest>
    <RpcName>DDR LISTER</RpcName>
    <RpcContext>CAPRI CONTEXT</RpcContext>
    <Parameters>
      <Parameter type="array">
        <ArrayEntry key="FILE">2</ArrayEntry>
        <ArrayEntry key="FIELDS">.01E;.02;.03</ArrayEntry>
        <ArrayEntry key="FLAGS">IP</ArrayEntry>
        <ArrayEntry key="XREF">#</ArrayEntry>
        <ArrayEntry key="MAX">1</ArrayEntry>
        <ArrayEntry key="FROM"> </ArrayEntry>
        <ArrayEntry key="PART">12345</ArrayEntry>
      </Parameter>
    </Parameters>
  </RpcRequest>
</VistaLink>
```

**Parameter types the client sends:**
- `type="string"` — simple scalar
- `type="list"` — ordered list, `<ListEntry index="N">value</ListEntry>`
- `type="array"` — key-value map, `<ArrayEntry key="K">value</ArrayEntry>`

The mock:
1. Reads `<RpcName>` and `<RpcContext>` (may differ from the stored context — use whichever is non-empty in the request, fall back to stored).
2. Looks up `"<context>/<rpcName>"` in the YAML registry.
3. For `DDR LISTER`, extracts `FILE` key from the array parameter and sub-dispatches (see §DDR Dispatch).
4. Returns the fixture response wrapped in `<Results>`.

#### Step 3 — Mock returns RPC response

```xml
<?xml version="1.0" encoding="UTF-8"?>
<VistaLink messageType="gov.va.med.vistalink.rpc.RpcResponse"
           xmlns="http://www.va.gov/vistalink/rpc">
  <RpcResponse>
    <ResultType>string</ResultType>
    <Results>[Data]
12345^PATIENT,TEST^M^2550601^70^999-99-9999</Results>
  </RpcResponse>
</VistaLink>
```

For multi-line responses (DDR LISTER packed format), the `<Results>` element contains embedded newlines — this is correct and expected by the client parser.

### Connection Lifecycle

- A `VistaLinkConnection` object is obtained from the pool and **reused** across many RPC calls.
- The connection is closed explicitly by the application via `conn.close()`.
- The mock should read frames in a loop until the TCP connection closes.
- Each frame is one complete XML document.
- The mock should handle **multiple context switches** (`XWB SET CONTEXT`) on the same connection.

### Key VistaLink XML Namespace

```
xmlns="http://www.va.gov/vistalink/adapter"     (connect/disconnect messages)
xmlns="http://www.va.gov/vistalink/rpc"         (rpc request/response messages)
```

The `messageType` attribute on `<VistaLink>` is the discriminator:
- `gov.va.med.vistalink.adapter.spi.VistaLinkDuzConnectRequest` → handshake
- `gov.va.med.vistalink.rpc.RpcRequest` → application RPC

### Go Implementation Notes — VistaLink

```go
// internal/vistalink/framing.go

func ReadFrame(conn net.Conn) ([]byte, error) {
    lenBuf := make([]byte, 5)
    if _, err := io.ReadFull(conn, lenBuf); err != nil {
        return nil, err
    }
    length, err := strconv.Atoi(strings.TrimSpace(string(lenBuf)))
    if err != nil {
        return nil, fmt.Errorf("invalid frame length %q: %w", lenBuf, err)
    }
    payload := make([]byte, length)
    _, err = io.ReadFull(conn, payload)
    return payload, err
}

func WriteFrame(conn net.Conn, payload []byte) error {
    header := fmt.Sprintf("%05d", len(payload))
    buf := make([]byte, 5+len(payload))
    copy(buf[:5], header)
    copy(buf[5:], payload)
    _, err := conn.Write(buf)
    return err
}
```

```go
// internal/vistalink/xml.go  — message type discrimination

const (
    msgTypeConnectRequest  = "gov.va.med.vistalink.adapter.spi.VistaLinkDuzConnectRequest"
    msgTypeRpcRequest      = "gov.va.med.vistalink.rpc.RpcRequest"
)

type VistaLinkEnvelope struct {
    XMLName     xml.Name `xml:"VistaLink"`
    MessageType string   `xml:"messageType,attr"`
    // Either connect or rpc child
    Connect *ConnectRequest `xml:"ConnectRequest"`
    Rpc     *RpcRequest     `xml:"RpcRequest"`
}

type ConnectRequest struct {
    DUZ           string `xml:"DUZ"`
    StationNumber string `xml:"StationNumber"`
}

type RpcRequest struct {
    RpcName    string       `xml:"RpcName"`
    RpcContext string       `xml:"RpcContext"`
    Parameters []Parameter  `xml:"Parameters>Parameter"`
}

type Parameter struct {
    Type        string       `xml:"type,attr"`
    Value       string       `xml:",chardata"`    // for type=string
    ListEntries []ListEntry  `xml:"ListEntry"`
    ArrayEntries []ArrayEntry `xml:"ArrayEntry"`
}

type ListEntry struct {
    Index string `xml:"index,attr"`
    Value string `xml:",chardata"`
}

type ArrayEntry struct {
    Key   string `xml:"key,attr"`
    Value string `xml:",chardata"`
}
```

---

## Protocol 2: Classic RPC Broker (XWB Binary over TCP)

### Background

Used by `RpcBroker` from `gov.va.med.lom.javaBroker`. Only `ClinicalDataServiceImpl.getRpcBroker()` and related methods use this path. The xinetd service on the Docker VistA image listens on port 19301 and runs `CACHEVMS^XWBTCPM`.

### Packet Format (New Broker — prefix `[XWB]`)

All packets in the "new broker" protocol start with the literal bytes `[XWB]` (5 bytes).

#### Connect Handshake

The very first packet from the client is a connection greeting:

```
[XWB]10304\nTCPconnect50^<clientIP>^<clientPort>^<token>\x04
```

Broken down:

| Bytes | Meaning |
|---|---|
| `[XWB]` | 5-byte magic prefix |
| `1` | version byte |
| `0304` | 4-byte padded message length field (not used in new broker) |
| `\n` | separator |
| `TCPconnect50^<ip>^<port>^<token>` | connect message body |
| `\x04` | EOT terminator |

The mock responds with either `accept` or `reject` (plain ASCII, no framing):
```
accept
```

#### Signon Sequence

After `accept`, the client sends RPC calls using the standard RPC packet format. The first RPCs are always part of signon:

1. `XUS SIGNON SETUP` — negotiates encryption keys
2. `XUS AV CODE` — sends encrypted access+verify codes

**You do not need to validate credentials in the mock.** Accept any access/verify code pair and return a successful signon response.

##### `XUS SIGNON SETUP` Response

```
000\x00\x00BUILD 13^4.2.7^1^0^0^0^0^0^1^1^1\r\n
012XWBSECURITY\r\n
026<20 random-looking chars>\r\n
\x04
```

The exact content of the security keys can be static. The client only uses them to encrypt the AV codes it sends back; since the mock won't validate those, anything works.

Minimal acceptable response:
```
000\x00\x00BUILD 13^4.2.7^1^0^0^0^0^0^1^1^1\r\n\x04
```

##### `XUS AV CODE` Response (success)

```
\x00\x0070\x00          PROVIDER,VISTAJS          10        500\r\n\x04
```

This is the "welcome" line with username, DUZ, and station.

Minimal acceptable mock response format for `XUS AV CODE`:
```go
response := "\x00\x00" +
    fmt.Sprintf("%-10d", duz) +        // DUZ, right-padded
    fmt.Sprintf("%-30s", userName) +   // username
    fmt.Sprintf("%-10s", station) +    // station
    "\r\n\x04"
```

#### Standard RPC Packet Format

After signon, each RPC call from the client follows this format:

```
[XWB]11302<spack(rpcVersion)><spack(rpcName)><paramSection>\x04
```

Concretely, with rpcVersion `"1.108"` (5 chars) and e.g. `"DDR LISTER"` (10 chars):

```
[XWB]11302 \x05 1.108 \x0a DDR LISTER <paramSection> \x04
           ^^^^  ^^^^  ^^^^ ^^^^^^^^^^
           spack spack  spack encodes  (10 = 0x0a = LF, not a separator)
```

Where:
- `[XWB]11302` — fixed 10-byte ASCII prefix
- **`spack(rpcVersion)`** — `chr(len(rpcVersion)) + rpcVersion`. The Java library sets rpcVersion = `"1.108"`, so this is `\x05` + `1.108`.
- **`spack(rpcName)`** — `chr(len(rpcName)) + rpcName`. **1-byte binary length**, identical to the Python caregraf client. For a 10-character name like `"DDR LISTER"`, this byte is `chr(10)` = `\x0a` (LF) — **not** a separator.
- **`<paramSection>`** — see below; there is **no total-section-length prefix**.
- `\x04` — EOT terminator.

> **Note (plan correction):** An earlier draft of this section described `<RPCNAMELEN3>` (3-digit ASCII) for the RPC name and `<PARAMLEN5>` (5-digit total-section length). Both are wrong. Confirmed by decompiling `ll-javaBroker-2.6.0.jar` (`RpcProtocolV2.class`): the library's `spack()` method uses a 1-byte binary cast (`(char)s.length()`), and there is no 5-digit total-section envelope. The Python caregraf client and the Java library use the same wire encoding.

#### Parameter Section Format

The parameter section encodes each parameter value as:
```
<TYPE1><VALLEN3><VALUE>
```
Where:
- `<TYPE1>` — 1 byte, `0` = literal value, `1` = reference (ignore), `2` = array
- `<VALLEN3>` — 3-byte zero-padded decimal length of the value
- `<VALUE>` — the value bytes

For **array parameters** (type `2`), the array is sent as a series of key-value pairs after the initial array marker, each in the form:
```
<KEYLEN3><KEY><VALLEN3><VALUE>
```
Terminated by a `000` (zero-length key) sentinel.

The full parameter section is terminated by `\x04`.

#### RPC Response Format

The server sends:
```
<SECBYTE><ERRLEN1><ERRDATA><RES>\x04
```
Where:
- `<SECBYTE>` — 1 byte, security info length (usually `\x00`)
- `<ERRLEN1>` — 1 byte, error string length (usually `\x00` for success)
- `<ERRDATA>` — error data (length from above, usually empty)
- `<RES>` — the response string (raw, no length prefix)
- `\x04` — EOT terminator

For simple success:
```go
func writeRpcResponse(conn net.Conn, result string) error {
    // \x00 = no security info, \x00 = no error
    payload := []byte{0x00, 0x00}
    payload = append(payload, []byte(result)...)
    payload = append(payload, 0x04) // EOT
    _, err := conn.Write(payload)
    return err
}
```

### Go Implementation Notes — XWB Broker

```go
// internal/broker/framing.go

// readPacket reads one complete XWB packet from the connection.
// Returns the RPC name, ordered list of string params, and map params.
func readPacket(conn net.Conn) (rpcName string, stringParams []string, arrayParam map[string]string, err error) {
    // 1. Read magic "[XWB]" (5 bytes)
    magic := make([]byte, 5)
    io.ReadFull(conn, magic)
    if string(magic) != "[XWB]" {
        err = fmt.Errorf("expected [XWB], got %q", magic)
        return
    }
    // 2. Read version byte (1)
    ver := make([]byte, 1)
    io.ReadFull(conn, ver)
    // 3. Read 4-digit marker + newline (e.g. "1302\n")
    marker := make([]byte, 5)
    io.ReadFull(conn, marker)
    // 4. Read 3-digit workstation ID segment length
    wkidLenBuf := make([]byte, 3)
    io.ReadFull(conn, wkidLenBuf)
    wkidLen, _ := strconv.Atoi(string(wkidLenBuf))
    if wkidLen > 0 {
        wkid := make([]byte, wkidLen)
        io.ReadFull(conn, wkid)
    }
    // 5. Read 5-digit message length
    msgLenBuf := make([]byte, 5)
    io.ReadFull(conn, msgLenBuf)
    msgLen, _ := strconv.Atoi(string(msgLenBuf))
    msg := make([]byte, msgLen)
    io.ReadFull(conn, msg)
    // 6. Read final \x04 EOT
    eot := make([]byte, 1)
    io.ReadFull(conn, eot)

    // Parse message body
    pos := 0
    nameLen, _ := strconv.Atoi(string(msg[pos:pos+3])); pos += 3
    rpcName = string(msg[pos:pos+nameLen]); pos += nameLen
    paramLen, _ := strconv.Atoi(string(msg[pos:pos+5])); pos += 5
    params := msg[pos:pos+paramLen]
    // Parse params
    stringParams, arrayParam = parseParams(params)
    return
}
```

---

## DDR Dispatch Logic

`DDR LISTER` is a special case because the same RPC name is used for queries against many different FileMan files. The mock must inspect the `FILE` key in the array parameter and select the appropriate sub-fixture from `ddr_fixtures`.

```go
// internal/config/config.go (excerpt)

func (r *Registry) ResolveDDRLister(arrayParams map[string]string) string {
    fileNum := arrayParams["FILE"]
    if fixture, ok := r.DDRFixtures[fileNum]; ok {
        return fixture.Response
    }
    // Default: return empty [Data] section
    return "[Data]\n"
}
```

The YAML `ddr_fixtures` map is keyed by FileMan file number (`"2"`, `"44"`, `"2.98"`, etc.).

---

## RPC Registry Lookup

```go
// internal/config/config.go

type Config struct {
    Settings    Settings              `yaml:"settings"`
    RPCs        map[string]RPCFixture `yaml:"rpcs"`
    DDRFixtures map[string]DDRFixture `yaml:"ddr_fixtures"`
}

type RPCFixture struct {
    Description string              `yaml:"description"`
    Handler     string              `yaml:"handler"`     // "ddr_lister" for special dispatch
    Response    string              `yaml:"response"`
    Conditional []ConditionalEntry  `yaml:"conditional"`
}

type ConditionalEntry struct {
    MatchParam  int    `yaml:"match_param"`
    MatchValue  string `yaml:"match_value"`
    Response    string `yaml:"response"`
}

type DDRFixture struct {
    Description string `yaml:"description"`
    Response    string `yaml:"response"`
}

// Resolve returns the response string for a given context + rpcName + params.
func (r *Registry) Resolve(context, rpcName string, params []string) string {
    key := context + "/" + rpcName
    fixture, ok := r.RPCs[key]
    if !ok {
        return "" // unknown RPC: return empty
    }
    if fixture.Handler == "ddr_lister" {
        arrayMap := paramsToMap(params)
        return r.ResolveDDRLister(arrayMap)
    }
    // Check conditional overrides
    for _, cond := range fixture.Conditional {
        idx := cond.MatchParam - 1 // 0-based
        if idx >= 0 && idx < len(params) && params[idx] == cond.MatchValue {
            return cond.Response
        }
    }
    return fixture.Response
}
```

---

## Request Event Log

Every RPC call (both protocols) is appended to a shared in-memory ring buffer:

```go
// internal/shared/log.go

type RPCEvent struct {
    Time      time.Time
    Protocol  string            // "vistalink" | "broker"
    RemoteAddr string
    Context   string
    RPCName   string
    Params    []string
    ArrayParam map[string]string
    Response  string
}

type EventLog struct {
    mu     sync.Mutex
    events []RPCEvent
    cap    int
    head   int
}

func (l *EventLog) Append(e RPCEvent) { ... }
func (l *EventLog) All() []RPCEvent   { ... }  // newest-first
```

The HTTP log server on port `8876` exposes these endpoints:

| Route | Description |
|---|---|
| `GET /log` | HTML table of recent RPC calls |
| `GET /log.json` | Same data as JSON array |
| `DELETE /log` | Clears the log |

**`GET /log` HTML response example:**

```html
<html>
<head><title>VistA Mock — RPC Log</title></head>
<body>
<h1>VistA Mock — RPC Log</h1>
<p><a href="/log.json">JSON</a> | <form method="POST" action="/log/clear" style="display:inline"><button>Clear</button></form></p>
<table border="1">
  <tr><th>Time</th><th>Proto</th><th>Remote</th><th>Context</th><th>RPC</th><th>Params</th><th>Response (first 200)</th></tr>
  <!-- rows from ring buffer -->
</table>
</body>
</html>
```

---

## `main.go`

```go
package main

import (
    "log"
    "os"
    "sync"

    "github.com/your-org/vista-mock/internal/broker"
    "github.com/your-org/vista-mock/internal/config"
    "github.com/your-org/vista-mock/internal/logserver"
    "github.com/your-org/vista-mock/internal/shared"
    "github.com/your-org/vista-mock/internal/vistalink"
)

func main() {
    cfgPath := os.Getenv("VISTA_MOCK_CONFIG")
    if cfgPath == "" {
        cfgPath = "/config/rpcs.yaml"
    }

    cfg, err := config.Load(cfgPath)
    if err != nil {
        log.Fatalf("failed to load config: %v", err)
    }

    eventLog := shared.NewEventLog(cfg.Settings.LogBufferSize)

    var wg sync.WaitGroup

    wg.Add(1)
    go func() {
        defer wg.Done()
        vistalink.Serve(cfg, eventLog)
    }()

    wg.Add(1)
    go func() {
        defer wg.Done()
        broker.Serve(cfg, eventLog)
    }()

    wg.Add(1)
    go func() {
        defer wg.Done()
        logserver.Serve(cfg, eventLog)
    }()

    wg.Wait()
}
```

---

## Dockerfile

```dockerfile
FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /vista-mock .

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /vista-mock /usr/local/bin/vista-mock
COPY config/ /config/
EXPOSE 9096 19205 8876
ENV VISTA_MOCK_CONFIG=/config/rpcs.yaml
CMD ["/usr/local/bin/vista-mock"]
```

---

## `docker-compose.yml` (Standalone — standalone file for the mock only)

```yaml
version: "3.9"
services:
  vista-mock:
    build: .
    ports:
      - "9096:9096"       # VistaLink
      - "19205:19205"     # Classic RPC Broker
      - "8876:8876"       # Log viewer
    volumes:
      - ./config:/config  # hot-reload config without rebuild
    environment:
      VISTA_MOCK_CONFIG: /config/rpcs.yaml
    restart: unless-stopped
```

To add this service to an existing Docker Compose file, add a `vista-mock` service entry with the same structure.

---

## Response Format Reference

### Packed DDR LISTER result
```
[Data]\r\n
<IEN>^<field1>^<field2>^...\r\n
```
- Lines are split on `\n`
- Each data line is split on `^` (caret), 1-based indexing (`VBStringUtils.piece(x, N)`)
- The parser scans for `[Errors]` (throws exception) then `[Data]` and returns all lines after it
- An empty data set is `[Data]\n` with no additional lines → returns empty `List<String>` → no iterations → calling code returns null/empty

### ORWPT DIEDON
- `"0"` → patient alive (boolean `false` for deceased)
- Any other value (e.g. `"3211003"`) → FileMan date of death

### ORWPT SELECT (19-piece caret-delimited)

**MUMPS source comment (ORWPT.SELECT verbatim):**
```
;  1    2   3   4    5      6    7    8       9       10      11  12
; NAME^SEX^DOB^SSN^LOCIEN^LOCNM^RMBD^CWAD^SENSITIVE^ADMITTED^CONV^SC^
; 13  14  15  16  17    18     19
; SC%^ICN^AGE^TS^TSSVC^SIGI^PRONOUN(S)
```

| Piece | Field | Notes |
|---|---|---|
| 1 | NAME | Patient name (not DFN — DFN is the input param) |
| 2 | SEX | |
| 3 | DOB | FileMan date |
| 4 | SSN | formatted |
| 5 | LOCIEN | Current location IEN |
| 6 | LOCNM | Current location name |
| 7 | RMBD | Room/bed |
| 8 | CWAD | Critical values (allergies, adverse reactions, etc.) |
| 9 | SENSITIVE | Sensitive patient flag |
| 10 | ADMITTED | Admitted flag |
| 11 | CONV | Conversion flag |
| 12 | SC | Service connected flag |
| 13 | SC% | Service connected percentage |
| 14 | ICN | Integration Control Number |
| 15 | AGE | Patient age |
| 16 | TS | Treating specialty |
| 17 | TSSVC | Treating specialty service |
| 18 | SIGI | Electronic signature indicator |
| 19 | PRONOUN(S) | Patient pronouns |

> **Note:** This RPC does NOT return phone numbers, addresses, or next-of-kin data. Those are obtained via separate `DDR LISTER` calls against file 2.

### SDES GET APPTS BY PATIENT DFN3 / SDES GET APPTS BY CLIN IEN 3 / SDES GET APPT BY APPT IEN

JSON object: `{"Appointment": [...]}`

Each appointment in the array:

```json
{
  "AppointmentIEN": 980001,
  "AppointmentTypeIEN": 9,
  "AppointmentType": "REGULAR",
  "LengthOfAppt": 30,
  "ResourceIEN": "7001",
  "AppointmentDateTime": "2026-04-15T09:00:00-05:00",
  "StartTimeFM": 3260415.09,
  "Status": "FUTURE",
  "CheckIn": "",
  "CheckInEntered": "",
  "CheckOut": "",
  "CancelDateTime": "",
  "AppointmentCancelled": "",
  "ConsultLink": "",
  "FollowUpVisit": "NO",
  "RequestIEN": "",
  "DesiredDateOfAppointment": "",
  "Note": [],
  "Patient": {
    "Name": "PATIENT,TEST",
    "ICN": "1008575678V504122",
    "Last4": 9999,
    "SSN": 999999999,
    "EligibilityIEN": 1,
    "DFN": 12345,
    "DateOfDeath": ""
  },
  "Resource": {
    "ClinicIEN": 501
  },
  "Clinic": {
    "Division": "DIVISION ONE",
    "StationNumber": "500",
    "Name": "PRIMARY CARE CLINIC",
    "PatientFriendlyName": "Primary Care",
    "PhysicalLocation": "Building 1, Room 101",
    "Telephone": "555-555-1000",
    "TelephoneExtension": "",
    "TimeZone": "US/Central",
    "TimeZoneDetails": [
      {"Offset": "-05:00", "TimeZoneCode": "CDT"},
      {"Offset": "-06:00", "TimeZoneCode": "CST"}
    ]
  }
}
```

Status values the application checks: `"FUTURE"`, `"CANCELLED"`, `"CHECKED IN"`, `"CHECKED OUT"`, `"NO SHOW"`.

Cancelled detection: any of (`CancelDateTime` non-empty) OR (`AppointmentCancelled == "CANCELLED"`) OR (status contains `"CANCELLED"`).

### SDES GET CLINIC INFO2

```json
{
  "Clinic": {
    "Abbreviation": "PCC",
    "AllowPatScheduling": "YES",
    "AllowableConsecutiveNoShows": 3,
    "ApptCancelLetter": "",
    "CHAR4": "PC",
    "CancelLetter": "",
    "CheckinCheckoutTime": "",
    "DefaultApptType": "REGULAR",
    "DefaultToPCPractitioner": "NO",
    "DisplayClinicAppt": "YES",
    "StationNumber": "500",
    "DivisionName": "DIVISION ONE",
    "DivisionIEN": "1",
    "ECheckinAllowed": "YES",
    "HolidaySchedule": "",
    "HourClinicDisplayBegins": 8,
    "Inactivate Date": "",
    "IncrementsPerHr": "4",
    "LengthOfAppt": 30,
    "MaxDaysForFutureBooking": 365,
    "MeetsAtThisFacility": "YES",
    "ClinicIEN": "501",
    "ClinicName": "PRIMARY CARE CLINIC",
    "NoShowLetter": "",
    "NoShowLetterIEN": "",
    "NonCountClinic": "NO",
    "OverbooksPerDayMax": 2,
    "PatientFriendlyName": "Primary Care",
    "PhysicalLocation": "Building 1, Room 101",
    "PreApptLetter": "",
    "Principal": "",
    "Reactivate Date": "",
    "ProhibitAccessToClinic": "NO",
    "ReqActionProfiles": "NO",
    "ReqXrayFilms": "NO",
    "Service": "MEDICINE",
    "StopCodeAMISNum": 323,
    "StopCodeName": "PRIMARY CARE/MEDICINE",
    "CreditStopCodeAMISNum": "",
    "CreditStopCodeName": "",
    "Telephone": "555-555-1000",
    "Timezone": "US/Central",
    "VariableApptLength": "NO",
    "WorkloadValidationCheckout": "NO",
    "Provider": {
      "Name": "SMITH,JOHN MD",
      "DefaultForClinic": "YES"
    }
  }
}
```

### SDEC APPADD

Parameters (25, positional list):

| # | Value | Notes |
|---|---|---|
| 1 | Start datetime (English) | e.g. `"APR 15, 2026@09:00"` |
| 2 | End datetime (English) | e.g. `"APR 15, 2026@09:30"` |
| 3 | Patient DFN | |
| 4 | SDEC Resource IEN | |
| 5 | Appointment length (minutes) | |
| 6 | Comment (double-quoted) | |
| 7 | Access type IEN | |
| 8 | Print routing slip (`"1"` / `"0"`) | |
| 9 | Allow multiple appts (`true`/`false`) | |
| 10 | Desired appt date (English date) | |
| 11 | Requested by | |
| 12 | Lab datetime | |
| 13 | Provider DUZ | |
| 14 | External ID | |
| 15 | Appt request type | |
| 16 | Service connected (`"YES"` / `"NO"`) | |
| 17 | SC% | |
| 18 | Clinic IEN | |
| 19 | EKG datetime | |
| 20 | X-ray datetime | |
| 21 | Appointment type | |
| 22 | Patient status | |
| 23 | Overbook (`"1"` / `"0"`) | |
| 24 | Parent request IEN | |
| 25 | Eligibility IEN | |

Success: `APPOINTMENTID` field in the returned global array is set to the booked appointment IEN.

Error: `ERRORID` field in the returned global array contains the error message. The response global header row is `"I00020APPOINTMENTID^T00020ERRORID"`.

> **Important correction from MUMPS source (SDEC07):** The error string keywords documented in the Java application code ("OVERBOOK NOT ALLOWED", "NO OPEN SLOTS") are **not literal strings** produced by VistA. The actual MUMPS error strings are:
> - Overbook rejection: `"OBM<numericCode>"` (e.g. `"OBM2"`) — the Java layer interprets this
> - Already booked: `"Appointment in <clinicName> already scheduled at the same time."`
> - Invalid resource: `"SDEC07 Error: Invalid Resource ID"`
> - No slots: not a discrete error — the overbook pre-check (`OBM`) fires first

For the mock, returning an empty response (no `ERRORID`) is sufficient to simulate success. To simulate an error, set `ERRORID` to any non-empty string.

### SDEC APPDEL

Parameters (9):

| # | Value |
|---|---|
| 1 | Appointment IEN |
| 2 | Status (e.g. `"PC"` = patient cancel) |
| 3 | Cancellation reason code |
| 4 | Remarks |
| 5 | Cancel datetime (English) |
| 6 | Cancelled by DUZ |
| 7 | `""` (source) |
| 8 | Reopen request flag |
| 9 | `""` (comment hashtags) |

Success: empty response.
Error: response starts with `T00020ERRORID` followed by error detail.

### SDEC CHECKIN

Parameters (4):

| # | Value |
|---|---|
| 1 | SDEC Appointment ID |
| 2 | Check-in datetime (SDECCDT, as string) |
| 3 | `""` (SDECCC, future use) |
| 4 | Provider DFN (or `""`) |

Success: any non-null response (empty string `""` is sufficient).

---

## How to Acquire Real Fixture Responses from a Running VistA

If you have access to a running VistA instance and the VEText application stack, you can capture real RPC responses to populate the YAML fixture file with accurate data. There are three approaches:

### Approach 1 — Enable VistA Audit Logging

On the VistA IRIS/Caché instance, enable the built-in RPC audit file (File `8994.1`):

1. Log into VistA with a privileged user (XUMGR security key required).
2. At the `OPTION NAME:` prompt, enter `XWB BROKER EDIT SITE PARAMETERS`.
3. Set `AUDIT ALL REMOTE PROCEDURES?` to `YES`.
4. Perform the VEText operations you want to capture (e.g. trigger an appointment lookup, a check-in, a cancellation).
5. Query the audit log via FileMan (`VA FileMan` → `Inquire to File Entries` → file `8994.1`) to see the exact RPC name, parameters, and results for each call.

### Approach 2 — Add Temporary Logging in VEText

In the VEText Java application, add a temporary debug logger around `conn.executeRPC(rpcRequest)` in `VistaUtil.java`:

```java
RpcResponse rpcResponse = conn.executeRPC(rpcRequest);
log.debug("RPC_MOCK_FIXTURE context={} rpc={} result={}",
    rpcRequest.getRpcContext(),
    rpcRequest.getRpcName(),
    rpcResponse.getResults());
```

Then run the application against real VistA, exercise each workflow, and grep the logs for `RPC_MOCK_FIXTURE`. The output is the exact string value you need to put in `response:` in the YAML.

**Key method to instrument:** every location that calls `conn.executeRPC(rpcRequest)` throughout:
- `VistaUtil.java` (6 methods: `getPhoneNumbers`, `getLocation`, `getPatientPhone`, `getPatientInfo`, `getPatientZipCodes`, `isPatientDeceased`)
- `AppointmentsUtil.java` (all SDEC RPC calls)
- `ClinicalDataServiceImpl.java` (all DDR and ORWPT calls)

### Approach 3 — Network Capture (tcpdump)

Since VistaLink uses plaintext XML frames over TCP, you can capture the wire exchange directly:

```bash
# On the server running VistA or VEText:
tcpdump -i any -A -s 0 'tcp port 9096' -w /tmp/vistalink.pcap

# Then open in Wireshark and follow TCP streams.
# Each stream will show the 5-byte length prefix + XML payload.
```

For each stream, manually extract XML blobs and identify:
- `<RpcName>` → the RPC name
- `<RpcContext>` → the context
- Array `<ArrayEntry key="FILE">` → for DDR dispatch
- `<Results>` in responses → the fixture to store

### What to Capture for Each Missing RPC

For **DDR LISTER File 52** (pharmacy), **File 404.42** (care team), and **File 403.5** (OE/RR list), the simplest approach is Approach 2, since these are called inside `ClinicalDataServiceImpl.java` in functions that are triggered by specific VEText UI flows (medication lists, team assignments, order tracking lists). Trigger those features in the UI, capture the log output, and paste the `result` string into the YAML.

For **VistaBroker high-level service calls** (`PatientVBService`, `UserVBService`, `MiscVBService`) these are EJB3 remote calls that themselves wrap VistaLink — capturing them requires instrumenting the `ll-vistabroker` EJB project rather than VEText directly, or using the tcpdump approach at the VistaLink layer.

---

## Adding a New RPC

### Step 1 — Identify the RPC

Find the call site in the application. Note:
- `rpcRequest.setRpcContext(...)` → the context string
- `rpcRequest.setRpcName(...)` → the RPC name
- `rpcRequest.getParams().setParam(N, type, value)` → parameters
- How `rpcResponse.getResults()` is parsed → determines response format

### Step 2 — Determine the Response Format

Look at what the code does with `rpcResponse.getResults()`:

| If the code does... | Response format |
|---|---|
| `VBStringUtils.getStringList(results)` + `parsePackedResult()` | DDR packed: `[Data]\n<ien>^f1^f2^...` |
| `rpcResponse.getResults()` directly split on `^` | Single caret-delimited line |
| `ObjectMapper.readTree(results)` | JSON |
| Null/empty check only | Empty string `""` suffices |
| `.equals("0")` check | Return `"0"` for the false/alive case |

### Step 3 — Add to `rpcs.yaml`

```yaml
rpcs:
  # ... existing entries ...
  
  "MY CONTEXT/MY NEW RPC":
    description: "What this RPC does"
    response: |
      <response string here>
```

The key format is exactly `"<context>/<rpcName>"` where both values are the verbatim strings passed to `setRpcContext()` and `setRpcName()`.

For a DDR LISTER call against a new file number, add to `ddr_fixtures`:

```yaml
ddr_fixtures:
  "123":           # FileMan file number as string
    description: "MY NEW FILEMAN FILE"
    response: |
      [Data]
      1^FIELD ONE VALUE^FIELD TWO VALUE^
```

### Step 4 — Add Conditional Responses (Optional)

If the same RPC should return different data depending on input:

```yaml
"SDECRPC/SDES GET APPT BY APPT IEN":
  description: "Single appointment lookup"
  response: |
    {"Appointment":[{ ... default ... }]}
  conditional:
    - match_param: 1          # first parameter (appointment IEN)
      match_value: "980002"   # only match this specific IEN
      response: |
        {"Appointment":[{ ... different appointment ... }]}
```

### Step 5 — Reload Config

The mock watches the config file for changes (use `fsnotify` or simply restart the container):

```bash
docker compose restart vista-mock
```

If `fsnotify` hot-reload is implemented (recommended), the mock reloads the YAML on each file change with no restart required.

---

## FileMan Date Format Reference

VistA uses **FileMan dates** — a decimal format where:
- Integer part = `YYYMMDD` where `YYY = year - 1700`
- Decimal part = `.HHMM` (hour and minute)

Examples:
- `3260401` = April 1, 2026 (no time)
- `3260401.09` = April 1, 2026 at 9:00 AM
- `3260415.1430` = April 15, 2026 at 2:30 PM

The mock does **not** need to interpret these — it just needs to return them verbatim in fixture responses exactly as the real VistA would.

---

## Known Unknowns / Incomplete Fixtures

The following RPCs are called by the application but require real VistA data to create complete fixtures. The mock will return default empty responses for these until populated:

| RPC / DDR File | Where Called | How to Capture |
|---|---|---|
| DDR LISTER File `52` (PHARMACY PATIENT) | `ClinicalDataServiceImpl.getMedications()` | Approach 2 on medications workflow |
| DDR LISTER File `404.42` (PATIENT ENROLLMENT) | `ClinicalDataServiceImpl` PCMM team queries | Approach 2 on team assignment workflow |
| DDR LISTER File `404.51` (TEAM PROVIDER) | `ClinicalDataServiceImpl` | Same as above |
| DDR LISTER File `403.5` (OE/RR LIST) | `ClinicalDataServiceImpl.getOrdersList()` | Approach 2 on orders workflow |
| `VistaBroker PatientVBService.findConsult()` | `AppointmentsServiceImpl.getConsult()` | Approach 3 (tcpdump at port 9096) |
| `VistaBroker PatientVBService.addConsultComment()` | `ConfirmProcessor`, `CancelProcessor` | Same |
| TIU RPCs via `UserVBService.createTiuNote()` | `ClinicalDataServiceImpl` | Same |

---

## Makefile

```makefile
.PHONY: build run test clean

build:
	go build -o bin/vista-mock .

run:
	VISTA_MOCK_CONFIG=config/rpcs.yaml go run .

test:
	go test ./...

docker-build:
	docker build -t vista-mock:latest .

docker-run:
	docker run --rm -p 9096:9096 -p 19205:19205 -p 8876:8876 \
		-v $(PWD)/config:/config \
		vista-mock:latest

clean:
	rm -f bin/vista-mock
```
