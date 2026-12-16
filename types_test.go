package mssql

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func variantReadBuffer(t *testing.T, baseType byte, props []byte, value []byte) *tdsBuffer {
	t.Helper()
	require.LessOrEqual(t, len(props), 0xff)

	var buf bytes.Buffer
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, int32(2+len(props)+len(value))))
	require.NoError(t, buf.WriteByte(baseType))
	require.NoError(t, buf.WriteByte(byte(len(props))))
	_, err := buf.Write(props)
	require.NoError(t, err)
	_, err = buf.Write(value)
	require.NoError(t, err)

	return &tdsBuffer{
		packetSize: buf.Len(),
		rbuf:       buf.Bytes(),
		rsize:      buf.Len(),
		final:      true,
	}
}

func variantNullReadBuffer(t *testing.T) *tdsBuffer {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, int32(0)))
	return &tdsBuffer{
		packetSize: buf.Len(),
		rbuf:       buf.Bytes(),
		rsize:      buf.Len(),
		final:      true,
	}
}

func variantReadBufferFromBytes(buf []byte) *tdsBuffer {
	return &tdsBuffer{
		packetSize: len(buf),
		rbuf:       buf,
		rsize:      len(buf),
		final:      true,
	}
}

func TestReadVariantTypeWithEncodingReturnsSQLVariantMetadata(t *testing.T) {
	assert.Nil(t, readVariantTypeWithEncoding(nil, variantNullReadBuffer(t), nil, msdsn.EncodeParameters{}))

	intValue := make([]byte, 4)
	binary.LittleEndian.PutUint32(intValue, uint32(0xfffffff6))
	realValue := make([]byte, 4)
	binary.LittleEndian.PutUint32(realValue, math.Float32bits(0.125))
	decimalValue := []byte{1, 0xd2, 0x04, 0x00, 0x00}
	timeValue := encodeTime(0, 0, 45, 123000000, 3)
	varbinaryProps := []byte{0x02, 0x00}
	varcharProps := []byte{0x09, 0x04, 0x00, 0x00, 0x34, 0x03, 0x00}

	tests := []struct {
		name string
		got  any
		want SQLVariant
	}{
		{
			name: "int width",
			got:  readVariantTypeWithEncoding(nil, variantReadBuffer(t, typeInt4, nil, intValue), nil, msdsn.EncodeParameters{}),
			want: SQLVariant{
				BaseTypeID: typeInt4,
				Value:      int64(-10),
			},
		},
		{
			name: "real width",
			got:  readVariantTypeWithEncoding(nil, variantReadBuffer(t, typeFlt4, nil, realValue), nil, msdsn.EncodeParameters{}),
			want: SQLVariant{
				BaseTypeID: typeFlt4,
				Value:      float64(0.125),
			},
		},
		{
			name: "decimal scale",
			got:  readVariantTypeWithEncoding(nil, variantReadBuffer(t, typeDecimalN, []byte{5, 2}, decimalValue), nil, msdsn.EncodeParameters{}),
			want: SQLVariant{
				BaseTypeID: typeDecimalN,
				Value:      []byte("12.34"),
				Scale:      2,
			},
		},
		{
			name: "time scale",
			got:  readVariantTypeWithEncoding(nil, variantReadBuffer(t, typeTimeN, []byte{3}, timeValue), nil, msdsn.EncodeParameters{}),
			want: SQLVariant{
				BaseTypeID: typeTimeN,
				Value:      time.Date(1, 1, 1, 0, 0, 45, 123000000, time.UTC),
				Scale:      3,
			},
		},
		{
			name: "binary value",
			got:  readVariantTypeWithEncoding(nil, variantReadBuffer(t, typeBigVarBin, varbinaryProps, []byte{0x12, 0x34}), nil, msdsn.EncodeParameters{}),
			want: SQLVariant{
				BaseTypeID: typeBigVarBin,
				Value:      []byte{0x12, 0x34},
			},
		},
		{
			name: "varchar value",
			got:  readVariantTypeWithEncoding(nil, variantReadBuffer(t, typeBigVarChar, varcharProps, []byte("abc")), nil, msdsn.EncodeParameters{}),
			want: SQLVariant{
				BaseTypeID: typeBigVarChar,
				Value:      "abc",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.got)
		})
	}
}

func TestWriteVariantTypeWithEncodingWritesSQLVariantLengthPrefix(t *testing.T) {
	var nullBuf bytes.Buffer
	require.NoError(t, writeVariantType(&nullBuf, typeInfo{TypeId: typeVariant}, nil, msdsn.EncodeParameters{}))
	assert.Equal(t, []byte{0, 0, 0, 0}, nullBuf.Bytes())

	payload := []byte{typeInt4, 0, 42, 0, 0, 0}
	var valueBuf bytes.Buffer
	require.NoError(t, writeVariantType(&valueBuf, typeInfo{TypeId: typeVariant, Size: len(payload)}, payload, msdsn.EncodeParameters{}))

	expected := []byte{6, 0, 0, 0}
	expected = append(expected, payload...)
	assert.Equal(t, expected, valueBuf.Bytes())
}

func TestBulkMakeParamEncodesSQLVariantValues(t *testing.T) {
	bulk := &Bulk{}
	col := columnStruct{ti: typeInfo{TypeId: typeVariant, Size: 8016}}
	tm := time.Date(2025, 1, 2, 3, 4, 5, 123456700, time.FixedZone("", 0))
	uid := []byte{0x6F, 0x96, 0x19, 0xFF, 0x8B, 0x86, 0xD0, 0x11, 0xB4, 0x2D, 0x00, 0xC0, 0x4F, 0xC9, 0x64, 0xFF}

	tests := []struct {
		name  string
		value any
		want  SQLVariant
	}{
		{
			name:  "int",
			value: int32(42),
			want:  SQLVariant{BaseTypeID: typeInt4, Value: int64(42)},
		},
		{
			name:  "nvarchar",
			value: "café ☕ 😀",
			want:  SQLVariant{BaseTypeID: typeNVarChar, Value: "café ☕ 😀"},
		},
		{
			name:  "varbinary",
			value: []byte{0x12, 0x34},
			want:  SQLVariant{BaseTypeID: typeBigVarBin, Value: []byte{0x12, 0x34}},
		},
		{
			name:  "bit",
			value: true,
			want:  SQLVariant{BaseTypeID: typeBit, Value: true},
		},
		{
			name:  "float",
			value: float64(0.125),
			want:  SQLVariant{BaseTypeID: typeFlt8, Value: float64(0.125)},
		},
		{
			name:  "datetimeoffset",
			value: tm,
			want:  SQLVariant{BaseTypeID: typeDateTimeOffsetN, Value: tm, Scale: 7},
		},
		{
			name:  "decimal sqlvariant",
			value: SQLVariant{BaseTypeID: typeDecimalN, Value: []byte("-0.5"), Scale: 1},
			want:  SQLVariant{BaseTypeID: typeDecimalN, Value: []byte("-0.5"), Scale: 1},
		},
		{
			name:  "money sqlvariant",
			value: SQLVariant{BaseTypeID: typeMoney, Value: []byte("1.2345"), Scale: 4},
			want:  SQLVariant{BaseTypeID: typeMoney, Value: []byte("1.2345"), Scale: 4},
		},
		{
			name:  "varchar sqlvariant",
			value: SQLVariant{BaseTypeID: typeBigVarChar, Value: "café ☕ 😀"},
			want:  SQLVariant{BaseTypeID: typeBigVarChar, Value: "café ☕ 😀"},
		},
		{
			name:  "guid sqlvariant",
			value: SQLVariant{BaseTypeID: typeGuid, Value: uid},
			want:  SQLVariant{BaseTypeID: typeGuid, Value: uid},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			param, err := bulk.makeParam(tt.value, col)
			require.NoError(t, err)
			require.Equal(t, uint8(typeVariant), param.ti.TypeId)

			var buf bytes.Buffer
			require.NoError(t, writeVariantType(&buf, param.ti, param.buffer, msdsn.EncodeParameters{}))
			got := readVariantTypeWithEncoding(nil, variantReadBufferFromBytes(buf.Bytes()), nil, msdsn.EncodeParameters{})
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBulkMakeParamEncodesNullSQLVariant(t *testing.T) {
	bulk := &Bulk{}
	col := columnStruct{ti: typeInfo{TypeId: typeVariant, Size: 8016}}

	param, err := bulk.makeParam(nil, col)
	require.NoError(t, err)
	require.Equal(t, uint8(typeVariant), param.ti.TypeId)

	var buf bytes.Buffer
	require.NoError(t, writeVariantType(&buf, param.ti, param.buffer, msdsn.EncodeParameters{}))
	assert.Nil(t, readVariantTypeWithEncoding(nil, variantReadBufferFromBytes(buf.Bytes()), nil, msdsn.EncodeParameters{}))
}

func TestConvertInputParameterAcceptsSQLVariant(t *testing.T) {
	input := SQLVariant{BaseTypeID: typeInt4, Value: int64(42)}
	got, err := convertInputParameter(input)
	require.NoError(t, err)
	assert.Equal(t, input, got)
}

func TestStmtMakeParamEncodesSQLVariant(t *testing.T) {
	stmt := &Stmt{}
	input := SQLVariant{BaseTypeID: typeBigVarChar, Value: "café ☕ 😀"}
	param, err := stmt.makeParam(input)
	require.NoError(t, err)
	require.Equal(t, uint8(typeVariant), param.ti.TypeId)

	var buf bytes.Buffer
	require.NoError(t, writeVariantType(&buf, param.ti, param.buffer, msdsn.EncodeParameters{}))
	got := readVariantTypeWithEncoding(nil, variantReadBufferFromBytes(buf.Bytes()), nil, msdsn.EncodeParameters{})
	assert.Equal(t, input, got)
}

func TestMakeGoLangScanType(t *testing.T) {
	tests := []struct {
		name     string
		typeInfo typeInfo
		expected reflect.Type
	}{
		{"typeInt1", typeInfo{TypeId: typeInt1}, reflect.TypeOf(int64(0))},
		{"typeInt2", typeInfo{TypeId: typeInt2}, reflect.TypeOf(int64(0))},
		{"typeInt4", typeInfo{TypeId: typeInt4}, reflect.TypeOf(int64(0))},
		{"typeInt8", typeInfo{TypeId: typeInt8}, reflect.TypeOf(int64(0))},
		{"typeFlt4", typeInfo{TypeId: typeFlt4}, reflect.TypeOf(float64(0))},
		{"typeFlt8", typeInfo{TypeId: typeFlt8}, reflect.TypeOf(float64(0))},
		{"typeVarChar", typeInfo{TypeId: typeVarChar}, reflect.TypeOf("")},
		{"typeNVarChar", typeInfo{TypeId: typeNVarChar}, reflect.TypeOf("")},
		{"typeDateTime", typeInfo{TypeId: typeDateTime}, reflect.TypeOf(time.Time{})},
		{"typeDateTim4", typeInfo{TypeId: typeDateTim4}, reflect.TypeOf(time.Time{})},
		{"typeIntN size 1", typeInfo{TypeId: typeIntN, Size: 1}, reflect.TypeOf(int64(0))},
		{"typeIntN size 2", typeInfo{TypeId: typeIntN, Size: 2}, reflect.TypeOf(int64(0))},
		{"typeIntN size 4", typeInfo{TypeId: typeIntN, Size: 4}, reflect.TypeOf(int64(0))},
		{"typeIntN size 8", typeInfo{TypeId: typeIntN, Size: 8}, reflect.TypeOf(int64(0))},
		{"typeFltN size 4", typeInfo{TypeId: typeFltN, Size: 4}, reflect.TypeOf(float64(0))},
		{"typeFltN size 8", typeInfo{TypeId: typeFltN, Size: 8}, reflect.TypeOf(float64(0))},
		{"typeBigVarBin", typeInfo{TypeId: typeBigVarBin}, reflect.TypeOf([]byte{})},
		{"typeBit", typeInfo{TypeId: typeBit}, reflect.TypeOf(true)},
		{"typeBitN", typeInfo{TypeId: typeBitN}, reflect.TypeOf(true)},
		{"typeDecimalN", typeInfo{TypeId: typeDecimalN}, reflect.TypeOf([]byte{})},
		{"typeNumericN", typeInfo{TypeId: typeNumericN}, reflect.TypeOf([]byte{})},
		{"typeMoney", typeInfo{TypeId: typeMoney, Size: 8}, reflect.TypeOf([]byte{})},
		{"typeMoney4", typeInfo{TypeId: typeMoney4, Size: 4}, reflect.TypeOf([]byte{})},
		{"typeMoneyN size 4", typeInfo{TypeId: typeMoneyN, Size: 4}, reflect.TypeOf([]byte{})},
		{"typeMoneyN size 8", typeInfo{TypeId: typeMoneyN, Size: 8}, reflect.TypeOf([]byte{})},
		{"typeDateTimeN size 4", typeInfo{TypeId: typeDateTimeN, Size: 4}, reflect.TypeOf(time.Time{})},
		{"typeDateTimeN size 8", typeInfo{TypeId: typeDateTimeN, Size: 8}, reflect.TypeOf(time.Time{})},
		{"typeDateTime2N", typeInfo{TypeId: typeDateTime2N}, reflect.TypeOf(time.Time{})},
		{"typeDateN", typeInfo{TypeId: typeDateN}, reflect.TypeOf(time.Time{})},
		{"typeTimeN", typeInfo{TypeId: typeTimeN}, reflect.TypeOf(time.Time{})},
		{"typeDateTimeOffsetN", typeInfo{TypeId: typeDateTimeOffsetN}, reflect.TypeOf(time.Time{})},
		{"typeBigVarChar", typeInfo{TypeId: typeBigVarChar}, reflect.TypeOf("")},
		{"typeBigChar", typeInfo{TypeId: typeBigChar}, reflect.TypeOf("")},
		{"typeNChar", typeInfo{TypeId: typeNChar}, reflect.TypeOf("")},
		{"typeGuid", typeInfo{TypeId: typeGuid}, reflect.TypeOf([]byte{})},
		{"typeXml", typeInfo{TypeId: typeXml}, reflect.TypeOf("")},
		{"typeText", typeInfo{TypeId: typeText}, reflect.TypeOf("")},
		{"typeNText", typeInfo{TypeId: typeNText}, reflect.TypeOf("")},
		{"typeImage", typeInfo{TypeId: typeImage}, reflect.TypeOf([]byte{})},
		{"typeBigBinary", typeInfo{TypeId: typeBigBinary}, reflect.TypeOf([]byte{})},
		{"typeVariant", typeInfo{TypeId: typeVariant}, reflect.TypeOf((*interface{})(nil)).Elem()},
		{"typeUdt", typeInfo{TypeId: typeUdt}, reflect.TypeOf([]byte{})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := makeGoLangScanType(tt.typeInfo)
			assert.Equal(t, tt.expected, got, "makeGoLangScanType()")
		})
	}
}

func TestMakeGoLangTypeName(t *testing.T) {
	tests := []struct {
		name       string
		typeInfo   typeInfo
		typeString string
	}{
		{"typeInt1", typeInfo{TypeId: typeInt1}, "TINYINT"},
		{"typeInt2", typeInfo{TypeId: typeInt2}, "SMALLINT"},
		{"typeInt4", typeInfo{TypeId: typeInt4}, "INT"},
		{"typeInt8", typeInfo{TypeId: typeInt8}, "BIGINT"},
		{"typeFlt4", typeInfo{TypeId: typeFlt4}, "REAL"},
		{"typeFlt8", typeInfo{TypeId: typeFlt8}, "FLOAT"},
		{"typeDateTime", typeInfo{TypeId: typeDateTime}, "DATETIME"},
		{"typeDateTim4", typeInfo{TypeId: typeDateTim4}, "SMALLDATETIME"},
		{"typeBigBinary", typeInfo{TypeId: typeBigBinary}, "BINARY"},
		{"typeIntN size 1", typeInfo{TypeId: typeIntN, Size: 1}, "TINYINT"},
		{"typeIntN size 2", typeInfo{TypeId: typeIntN, Size: 2}, "SMALLINT"},
		{"typeIntN size 4", typeInfo{TypeId: typeIntN, Size: 4}, "INT"},
		{"typeIntN size 8", typeInfo{TypeId: typeIntN, Size: 8}, "BIGINT"},
		{"typeFltN size 4", typeInfo{TypeId: typeFltN, Size: 4}, "REAL"},
		{"typeFltN size 8", typeInfo{TypeId: typeFltN, Size: 8}, "FLOAT"},
		{"typeBit", typeInfo{TypeId: typeBit}, "BIT"},
		{"typeBitN", typeInfo{TypeId: typeBitN}, "BIT"},
		{"typeDecimalN", typeInfo{TypeId: typeDecimalN}, "DECIMAL"},
		{"typeNumericN", typeInfo{TypeId: typeNumericN}, "DECIMAL"},
		{"typeMoney", typeInfo{TypeId: typeMoney, Size: 8}, "MONEY"},
		{"typeMoney4", typeInfo{TypeId: typeMoney4, Size: 4}, "SMALLMONEY"},
		{"typeMoneyN size 4", typeInfo{TypeId: typeMoneyN, Size: 4}, "SMALLMONEY"},
		{"typeMoneyN size 8", typeInfo{TypeId: typeMoneyN, Size: 8}, "MONEY"},
		{"typeDateTimeN size 4", typeInfo{TypeId: typeDateTimeN, Size: 4}, "SMALLDATETIME"},
		{"typeDateTimeN size 8", typeInfo{TypeId: typeDateTimeN, Size: 8}, "DATETIME"},
		{"typeDateTime2N", typeInfo{TypeId: typeDateTime2N}, "DATETIME2"},
		{"typeDateN", typeInfo{TypeId: typeDateN}, "DATE"},
		{"typeTimeN", typeInfo{TypeId: typeTimeN}, "TIME"},
		{"typeDateTimeOffsetN", typeInfo{TypeId: typeDateTimeOffsetN}, "DATETIMEOFFSET"},
		{"typeBigVarBin", typeInfo{TypeId: typeBigVarBin}, "VARBINARY"},
		{"typeBigVarChar", typeInfo{TypeId: typeBigVarChar}, "VARCHAR"},
		{"typeBigChar", typeInfo{TypeId: typeBigChar}, "CHAR"},
		{"typeNVarChar", typeInfo{TypeId: typeNVarChar}, "NVARCHAR"},
		{"typeNChar", typeInfo{TypeId: typeNChar}, "NCHAR"},
		{"typeVarChar", typeInfo{TypeId: typeVarChar}, "VARCHAR"},
		{"typeGuid", typeInfo{TypeId: typeGuid}, "UNIQUEIDENTIFIER"},
		{"typeXml", typeInfo{TypeId: typeXml}, "XML"},
		{"typeText", typeInfo{TypeId: typeText}, "TEXT"},
		{"typeNText", typeInfo{TypeId: typeNText}, "NTEXT"},
		{"typeImage", typeInfo{TypeId: typeImage}, "IMAGE"},
		{"typeVariant", typeInfo{TypeId: typeVariant}, "SQL_VARIANT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer handlePanic(t)
			got := makeGoLangTypeName(tt.typeInfo)
			assert.Equal(t, tt.typeString, got, "makeGoLangTypeName()")
		})
	}
}

func TestMakeGoLangTypeLength(t *testing.T) {
	tests := []struct {
		name       string
		typeInfo   typeInfo
		typeLen    int64
		typeVarLen bool
	}{
		{"typeDateTime", typeInfo{TypeId: typeDateTime}, 0, false},
		{"typeDateTim4", typeInfo{TypeId: typeDateTim4}, 0, false},
		{"typeBigVarChar max", typeInfo{TypeId: typeBigVarChar, Size: 0xffff}, 2147483645, true},
		{"typeBigVarChar 10", typeInfo{TypeId: typeBigVarChar, Size: 10}, 10, true},
		{"typeBigBinary 30", typeInfo{TypeId: typeBigBinary, Size: 30}, 30, true},
		{"typeNVarChar max", typeInfo{TypeId: typeNVarChar, Size: 0xffff}, 1073741822, true},
		{"typeNVarChar 20", typeInfo{TypeId: typeNVarChar, Size: 20}, 10, true},
		{"typeBigVarBin max", typeInfo{TypeId: typeBigVarBin, Size: 0xffff}, 2147483645, true},
		{"typeBigVarBin 50", typeInfo{TypeId: typeBigVarBin, Size: 50}, 50, true},
		{"typeBigChar 100", typeInfo{TypeId: typeBigChar, Size: 100}, 100, true},
		{"typeNChar 40", typeInfo{TypeId: typeNChar, Size: 40}, 20, true},
		{"typeVarChar 25", typeInfo{TypeId: typeVarChar, Size: 25}, 25, true},
		{"typeText", typeInfo{TypeId: typeText}, 2147483647, true},
		{"typeNText", typeInfo{TypeId: typeNText}, 1073741823, true},
		{"typeImage", typeInfo{TypeId: typeImage}, 2147483647, true},
		{"typeXml", typeInfo{TypeId: typeXml}, 1073741822, true},
		{"typeInt4 not variable", typeInfo{TypeId: typeInt4}, 0, false},
		{"typeDecimalN not variable", typeInfo{TypeId: typeDecimalN}, 0, false},
		{"typeGuid", typeInfo{TypeId: typeGuid}, 0, false},
		{"typeVariant", typeInfo{TypeId: typeVariant}, 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer handlePanic(t)
			n, v := makeGoLangTypeLength(tt.typeInfo)
			assert.Equal(t, tt.typeVarLen, v, "makeGoLangTypeLength() varLen")
			assert.Equal(t, tt.typeLen, n, "makeGoLangTypeLength() length")
		})
	}
}

func TestMakeGoLangTypePrecisionScale(t *testing.T) {
	tests := []struct {
		name     string
		typeInfo typeInfo
		prec     int64
		scale    int64
		hasPrec  bool
	}{
		{"typeDateTime", typeInfo{TypeId: typeDateTime}, 0, 0, false},
		{"typeDateTim4", typeInfo{TypeId: typeDateTim4}, 0, 0, false},
		{"typeBigBinary", typeInfo{TypeId: typeBigBinary}, 0, 0, false},
		{"typeDecimalN", typeInfo{TypeId: typeDecimalN, Prec: 18, Scale: 4}, 18, 4, true},
		{"typeNumericN", typeInfo{TypeId: typeNumericN, Prec: 38, Scale: 10}, 38, 10, true},
		{"typeMoneyN size 4", typeInfo{TypeId: typeMoneyN, Size: 4}, 0, 0, false},
		{"typeMoneyN size 8", typeInfo{TypeId: typeMoneyN, Size: 8}, 0, 0, false},
		{"typeMoney", typeInfo{TypeId: typeMoney, Size: 8}, 0, 0, false},
		{"typeMoney4", typeInfo{TypeId: typeMoney4, Size: 4}, 0, 0, false},
		{"typeDateTime2N", typeInfo{TypeId: typeDateTime2N, Prec: 27, Scale: 7}, 27, 7, true},
		{"typeDateTimeOffsetN", typeInfo{TypeId: typeDateTimeOffsetN, Prec: 34, Scale: 5}, 34, 5, true},
		{"typeTimeN", typeInfo{TypeId: typeTimeN, Prec: 16, Scale: 3}, 16, 3, true},
		{"typeInt4", typeInfo{TypeId: typeInt4}, 0, 0, false},
		{"typeBit", typeInfo{TypeId: typeBit}, 0, 0, false},
		{"typeFltN size 4", typeInfo{TypeId: typeFltN, Size: 4}, 0, 0, false},
		{"typeFltN size 8", typeInfo{TypeId: typeFltN, Size: 8}, 0, 0, false},
		{"typeDateTimeN size 4", typeInfo{TypeId: typeDateTimeN, Size: 4}, 0, 0, false},
		{"typeDateTimeN size 8", typeInfo{TypeId: typeDateTimeN, Size: 8}, 0, 0, false},
		{"typeDateN", typeInfo{TypeId: typeDateN}, 0, 0, false},
		{"typeBigVarBin", typeInfo{TypeId: typeBigVarBin}, 0, 0, false},
		{"typeVarChar", typeInfo{TypeId: typeVarChar}, 0, 0, false},
		{"typeNVarChar", typeInfo{TypeId: typeNVarChar}, 0, 0, false},
		{"typeGuid", typeInfo{TypeId: typeGuid}, 0, 0, false},
		{"typeXml", typeInfo{TypeId: typeXml}, 0, 0, false},
		{"typeText", typeInfo{TypeId: typeText}, 0, 0, false},
		{"typeNText", typeInfo{TypeId: typeNText}, 0, 0, false},
		{"typeImage", typeInfo{TypeId: typeImage}, 0, 0, false},
		{"typeVariant", typeInfo{TypeId: typeVariant}, 0, 0, false},
		{"typeUdt", typeInfo{TypeId: typeUdt}, 0, 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer handlePanic(t)
			prec, scale, hasPrec := makeGoLangTypePrecisionScale(tt.typeInfo)
			assert.Equal(t, tt.hasPrec, hasPrec, "makeGoLangTypePrecisionScale() hasPrec")
			assert.Equal(t, tt.prec, prec, "makeGoLangTypePrecisionScale() prec")
			assert.Equal(t, tt.scale, scale, "makeGoLangTypePrecisionScale() scale")
		})
	}
}

func TestMakeDecl(t *testing.T) {
	tests := []struct {
		name     string
		typeInfo typeInfo
		expected string
	}{
		{"varchar(max)", typeInfo{TypeId: typeVarChar, Size: 0xffff}, "varchar(max)"},
		{"varchar(8000)", typeInfo{TypeId: typeVarChar, Size: 8000}, "varchar(8000)"},
		{"varchar(4001)", typeInfo{TypeId: typeVarChar, Size: 4001}, "varchar(4001)"},
		{"nvarchar(max)", typeInfo{TypeId: typeNVarChar, Size: 0xffff}, "nvarchar(max)"},
		{"nvarchar(4000)", typeInfo{TypeId: typeNVarChar, Size: 8000}, "nvarchar(4000)"},
		{"nvarchar(2001)", typeInfo{TypeId: typeNVarChar, Size: 4002}, "nvarchar(2001)"},
		{"varbinary(max)", typeInfo{TypeId: typeBigVarBin, Size: 0xffff}, "varbinary(max)"},
		{"varbinary(8000)", typeInfo{TypeId: typeBigVarBin, Size: 8000}, "varbinary(8000)"},
		{"varbinary(4001)", typeInfo{TypeId: typeBigVarBin, Size: 4001}, "varbinary(4001)"},
		{"typeNull", typeInfo{TypeId: typeNull}, "nvarchar(1)"},
		{"typeInt1", typeInfo{TypeId: typeInt1}, "tinyint"},
		{"typeInt2", typeInfo{TypeId: typeInt2}, "smallint"},
		{"typeInt4", typeInfo{TypeId: typeInt4}, "int"},
		{"typeInt8", typeInfo{TypeId: typeInt8}, "bigint"},
		{"typeFlt4", typeInfo{TypeId: typeFlt4}, "real"},
		{"typeFlt8", typeInfo{TypeId: typeFlt8}, "float"},
		{"typeBit", typeInfo{TypeId: typeBit}, "bit"},
		{"typeBitN", typeInfo{TypeId: typeBitN}, "bit"},
		{"typeBigBinary 50", typeInfo{TypeId: typeBigBinary, Size: 50}, "binary(50)"},
		{"typeIntN size 1", typeInfo{TypeId: typeIntN, Size: 1}, "tinyint"},
		{"typeIntN size 2", typeInfo{TypeId: typeIntN, Size: 2}, "smallint"},
		{"typeIntN size 4", typeInfo{TypeId: typeIntN, Size: 4}, "int"},
		{"typeIntN size 8", typeInfo{TypeId: typeIntN, Size: 8}, "bigint"},
		{"typeFltN size 4", typeInfo{TypeId: typeFltN, Size: 4}, "real"},
		{"typeFltN size 8", typeInfo{TypeId: typeFltN, Size: 8}, "float"},
		{"typeDecimalN", typeInfo{TypeId: typeDecimalN, Prec: 18, Scale: 4}, "decimal(18, 4)"},
		{"typeDecimal", typeInfo{TypeId: typeDecimal, Prec: 10, Scale: 2}, "decimal(10, 2)"},
		{"typeNumericN", typeInfo{TypeId: typeNumericN, Prec: 20, Scale: 5}, "numeric(20, 5)"},
		{"typeNumeric", typeInfo{TypeId: typeNumeric, Prec: 15, Scale: 3}, "numeric(15, 3)"},
		{"typeMoney4", typeInfo{TypeId: typeMoney4}, "smallmoney"},
		{"typeMoney", typeInfo{TypeId: typeMoney}, "money"},
		{"typeMoneyN size 4", typeInfo{TypeId: typeMoneyN, Size: 4}, "smallmoney"},
		{"typeMoneyN size 8", typeInfo{TypeId: typeMoneyN, Size: 8}, "money"},
		{"typeDateTime", typeInfo{TypeId: typeDateTime}, "datetime"},
		{"typeDateTim4", typeInfo{TypeId: typeDateTim4}, "smalldatetime"},
		{"typeDateTimeN size 4", typeInfo{TypeId: typeDateTimeN, Size: 4}, "smalldatetime"},
		{"typeDateTimeN size 8", typeInfo{TypeId: typeDateTimeN, Size: 8}, "datetime"},
		{"typeDateTime2N", typeInfo{TypeId: typeDateTime2N, Scale: 7}, "datetime2(7)"},
		{"typeDateN", typeInfo{TypeId: typeDateN}, "date"},
		{"typeTimeN size 5", typeInfo{TypeId: typeTimeN, Scale: 5}, "time(5)"},
		{"typeTimeN size 7", typeInfo{TypeId: typeTimeN, Scale: 7}, "time"},
		{"typeDateTimeOffsetN", typeInfo{TypeId: typeDateTimeOffsetN, Scale: 3}, "datetimeoffset(3)"},
		{"typeText", typeInfo{TypeId: typeText}, "text"},
		{"typeNText", typeInfo{TypeId: typeNText}, "ntext"},
		{"typeBigVarChar 100", typeInfo{TypeId: typeBigVarChar, Size: 100}, "varchar(100)"},
		{"typeBigVarChar max", typeInfo{TypeId: typeBigVarChar, Size: 0xffff}, "varchar(max)"},
		{"typeBigChar 50", typeInfo{TypeId: typeBigChar, Size: 50}, "char(50)"},
		{"typeNChar 30", typeInfo{TypeId: typeNChar, Size: 60}, "nchar(30)"},
		{"typeGuid", typeInfo{TypeId: typeGuid}, "uniqueidentifier"},
		{"typeVariant", typeInfo{TypeId: typeVariant}, "sql_variant"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer handlePanic(t)
			got := makeDecl(tt.typeInfo)
			assert.Equal(t, tt.expected, got, "makeDecl()")
		})
	}
}

func handlePanic(t *testing.T) {
	if r := recover(); r != nil {
		assert.Fail(t, "recovered panic", "%v", r)
	}
}

// TestReadFixedType_Flt4_ReturnsFloat64 verifies that REAL (typeFlt4) values
// returned by readFixedType are widened to float64, matching the scan type
// advertised by ColumnTypeScanType and the database/sql contract. Returning
// float32 here previously caused downstream scan failures for *float64 destinations.
func TestReadFixedType_Flt4_ReturnsFloat64(t *testing.T) {
	const want = float32(3.14)

	ti := typeInfo{TypeId: typeFlt4, Size: 4, Buffer: make([]byte, 4)}
	binary.LittleEndian.PutUint32(ti.Buffer, math.Float32bits(want))

	buf := newTdsBuffer(512, nil)
	copy(buf.rbuf[:4], ti.Buffer)
	buf.rpos = 0
	buf.rsize = 4

	got := readFixedType(&ti, buf, nil, msdsn.EncodeParameters{Timezone: time.UTC})

	gotF64, ok := got.(float64)
	if !ok {
		t.Fatalf("readFixedType returned %T, want float64", got)
	}
	assert.Equal(t, float64(want), gotF64)
}

// plpStream builds a PLP byte stream carrying payload but advertising
// advertisedSize as its total length, which a server may set larger than the
// data that follows.
func plpStream(advertisedSize uint64, payload []byte) []byte {
	out := make([]byte, 0, 8+4+len(payload)+4)
	var sz [8]byte
	binary.LittleEndian.PutUint64(sz[:], advertisedSize)
	out = append(out, sz[:]...)

	var chunk [4]byte
	binary.LittleEndian.PutUint32(chunk[:], uint32(len(payload)))
	out = append(out, chunk[:]...)
	out = append(out, payload...)

	// PLP terminator: a zero-length chunk.
	out = append(out, 0, 0, 0, 0)
	return out
}

// readPLPStream feeds a prebuilt PLP stream through readPLPType.
func readPLPStream(stream []byte) interface{} {
	buf := newTdsBuffer(uint16(len(stream)), nil)
	copy(buf.rbuf[:len(stream)], stream)
	buf.rpos = 0
	buf.rsize = len(stream)
	buf.final = true

	ti := typeInfo{TypeId: typeBigVarBin}
	return readPLPType(&ti, buf, nil, msdsn.EncodeParameters{})
}

// TestReadPLPType_OversizedLengthPanics is a regression test for issue #218:
// readPLPType used the untrusted advertised length as the initial buffer
// capacity, so a crafted size aborted the process with an OOM. A (max) LOB tops
// out at 2 GB - 1 byte, so anything larger is a malformed stream and must be
// rejected before it reaches make().
func TestReadPLPType_OversizedLengthPanics(t *testing.T) {
	sizes := map[string]uint64{
		"72 petabytes":     0x00FFFFFFFFFFFFFF,
		"one over the max": _MAX_PLP_LEN + 1,
	}

	for name, size := range sizes {
		t.Run(name, func(t *testing.T) {
			defer func() {
				v := recover()
				if v == nil {
					t.Fatalf("expected panic for PLP length %d", size)
				}
				err, ok := v.(error)
				if !ok {
					t.Fatalf("recovered %T, want error", v)
				}
				assert.Contains(t, err.Error(), "exceeds the maximum LOB size")
			}()

			readPLPStream(plpStream(size, []byte("actual payload is tiny")))
		})
	}
}

// TestReadPLPType_OverAdvertisedLengthAccepted verifies a size within the limit
// is still read normally even when it overstates the payload that follows,
// which a legitimate server is allowed to do. The size stays well below
// _MAX_PLP_LEN so the test does not preallocate 2 GB.
func TestReadPLPType_OverAdvertisedLengthAccepted(t *testing.T) {
	payload := []byte("short payload, large advertised size")
	got := readPLPStream(plpStream(1<<20, payload))

	gotBytes, ok := got.([]byte)
	if !ok {
		t.Fatalf("readPLPType returned %T, want []byte", got)
	}
	assert.Equal(t, payload, gotBytes)
}

// TestReadPLPType_UnknownLength verifies the _UNKNOWN_PLP_LEN path still decodes
// correctly.
func TestReadPLPType_UnknownLength(t *testing.T) {
	payload := []byte("streamed without a known length")
	stream := plpStream(_UNKNOWN_PLP_LEN, payload)

	buf := newTdsBuffer(uint16(len(stream)), nil)
	copy(buf.rbuf[:len(stream)], stream)
	buf.rpos = 0
	buf.rsize = len(stream)
	buf.final = true

	ti := typeInfo{TypeId: typeBigVarBin}
	got := readPLPType(&ti, buf, nil, msdsn.EncodeParameters{})

	gotBytes, ok := got.([]byte)
	if !ok {
		t.Fatalf("readPLPType returned %T, want []byte", got)
	}
	assert.Equal(t, payload, gotBytes)
}

func TestColumnTypeSystemTypeID(t *testing.T) {
	encrypted := Rows{cols: []columnStruct{{Flags: colFlagEncrypted, cryptoMeta: &cryptoMetadata{typeInfo: typeInfo{TypeId: typeNumericN}}}}}
	id, valid := encrypted.ColumnTypeSystemTypeID(0)
	require.True(t, valid)
	require.Equal(t, uint8(108), id)
	for _, tc := range []struct {
		token byte
		size  int
		want  byte
	}{
		{typeIntN, 1, 48}, {typeIntN, 2, 52}, {typeIntN, 4, 56}, {typeIntN, 8, 127}, {typeFltN, 4, 59}, {typeFltN, 8, 62}, {typeMoneyN, 4, 122}, {typeMoneyN, 8, 60}, {typeDateTimeN, 4, 58}, {typeDateTimeN, 8, 61}, {typeBit, 1, 104}, {typeNumericN, 9, 108}, {typeDecimalN, 9, 106}, {typeIntN, 3, 0}, {typeNull, 0, 0},
	} {
		cols := []columnStruct{{ti: typeInfo{TypeId: tc.token, Size: tc.size}}}
		for _, lookup := range []func(int) (uint8, bool){(&Rows{cols: cols}).ColumnTypeSystemTypeID, (&Rowsq{cols: cols}).ColumnTypeSystemTypeID} {
			got, ok := lookup(0)
			require.Equal(t, tc.want != 0, ok)
			require.Equal(t, tc.want, got)
		}
	}
}

func TestRowversionSystemTypeID(t *testing.T) {
	cols := []columnStruct{
		{ti: typeInfo{TypeId: typeBigBinary, Size: 8, UserType: 0x50}},
		{ti: typeInfo{TypeId: typeBigVarBin, Size: 8, UserType: 0x50}},
		{ti: typeInfo{TypeId: typeBigBinary, Size: 8}},
		{ti: typeInfo{TypeId: typeBigVarBin, Size: 8}},
	}
	for _, lookup := range []func(int) (uint8, bool){(&Rows{cols: cols}).ColumnTypeSystemTypeID, (&Rowsq{cols: cols}).ColumnTypeSystemTypeID} {
		for i, want := range []uint8{189, 189, 173, 165} {
			id, ok := lookup(i)
			require.True(t, ok)
			require.Equal(t, want, id)
		}
	}
}
