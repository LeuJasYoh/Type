//go:build !windows

package ocr

import "fmt"

func unsupportedOS() error {
	return fmt.Errorf("%w：离线 OCR 目前仅支持 Windows 10/11 自带的 Windows.Media.Ocr，当前系统暂不支持", ErrOCRUnavailable)
}

// Recognize 在非 Windows 系统上始终返回包装 ErrOCRUnavailable 的错误。
func (s *Service) Recognize(image []byte) (Result, error) {
	if _, err := validateImage(image); err != nil {
		return Result{}, err
	}
	return Result{}, unsupportedOS()
}

// RecognizeWithLanguage 在非 Windows 系统上始终返回包装 ErrOCRUnavailable 的错误。
func (s *Service) RecognizeWithLanguage(image []byte, language string) (Result, error) {
	if _, err := validateImage(image); err != nil {
		return Result{}, err
	}
	return Result{}, unsupportedOS()
}

// Languages 在非 Windows 系统上始终返回包装 ErrOCRUnavailable 的错误。
func (s *Service) Languages() ([]string, error) {
	return nil, unsupportedOS()
}
